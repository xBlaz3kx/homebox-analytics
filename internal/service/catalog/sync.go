package catalog

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/zap"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/observability"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/search"
)

const indexBatchSize = 64

// Sync mirrors Homebox items into the search index. Items whose updatedAt is unchanged are
// skipped unless their vendors changed; changed items are re-embedded only when their content hash
// differs.
func (s *Service) Sync(ctx context.Context) (stats SyncStats, err error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	ctx, span := tracer.Start(ctx, "catalog.Sync")
	start := time.Now()
	defer func() {
		span.SetAttributes(
			attribute.Int("items.seen", stats.Seen),
			attribute.Int("items.unchanged", stats.Unchanged),
			attribute.Int("items.upserted", stats.Upserted),
			attribute.Int("items.deleted", stats.Deleted),
		)
		s.metrics.syncDuration.Record(ctx, time.Since(start).Seconds())
		s.metrics.syncItems.Add(ctx, int64(stats.Unchanged), metric.WithAttributes(attribute.String("result", "unchanged")))
		s.metrics.syncItems.Add(ctx, int64(stats.Upserted), metric.WithAttributes(attribute.String("result", "upserted")))
		s.metrics.syncItems.Add(ctx, int64(stats.Deleted), metric.WithAttributes(attribute.String("result", "deleted")))
		if err == nil {
			s.metrics.lastSync.Store(time.Now().Unix())
		}
		observability.End(span, &err)
	}()

	summaries, err := s.homebox.ListAllEntities(ctx, nil)
	if err != nil {
		return stats, fmt.Errorf("list homebox items: %w", err)
	}

	existing, err := s.points.Scroll(ctx, nil)
	if err != nil {
		return stats, fmt.Errorf("scroll index: %w", err)
	}
	indexed := make(map[string]map[string]any, len(existing))
	for _, h := range existing {
		indexed[h.ID] = h.Payload
	}

	vendors, err := s.vendors.ListVendors(ctx)
	if err != nil {
		return stats, fmt.Errorf("list vendors: %w", err)
	}

	seen := make(map[string]struct{}, len(summaries))
	var batch []search.Document
	for _, sum := range summaries {
		if sum.Archived {
			continue
		}
		stats.Seen++
		seen[sum.ID] = struct{}{}

		payload, ok := indexed[sum.ID]
		updatedAt := sum.UpdatedAt.UTC().Format(time.RFC3339Nano)
		// Items indexed before vendor tagging lack the Homebox vendor and are fetched once.
		homeboxVendor, tagged := payload[fieldHomeboxVendor].(string)
		if ok && tagged && payload[fieldUpdatedAt] == updatedAt && payload[fieldModel] == s.cfg.EmbeddingModel {
			// Purchases and code links add vendors without always changing the item in Homebox.
			tags := vendorPayload(homeboxVendor, vendors[sum.ID])
			if slices.Equal(payloadStrings(payload, fieldVendors), tags[fieldVendors].([]string)) {
				stats.Unchanged++
				continue
			}
			if err := s.points.SetPayload(ctx, sum.ID, tags); err != nil {
				return stats, fmt.Errorf("refresh vendors of %s: %w", sum.ID, err)
			}
			stats.Upserted++
			continue
		}

		entity, err := s.homebox.GetEntity(ctx, sum.ID)
		if err != nil {
			return stats, fmt.Errorf("get homebox item %s: %w", sum.ID, err)
		}
		doc, err := buildDocument(entity, vendors[sum.ID], s.cfg.CodeFields, s.cfg.EmbeddingModel)
		if err != nil {
			return stats, fmt.Errorf("build document for %s: %w", sum.ID, err)
		}

		// Quantity changes bump updatedAt without changing searchable content.
		if ok && payload[fieldContentHash] == doc.Payload[fieldContentHash] {
			refresh := vendorPayload(entity.PurchaseFrom, vendors[sum.ID])
			refresh[fieldUpdatedAt] = doc.Payload[fieldUpdatedAt]
			if err := s.points.SetPayload(ctx, sum.ID, refresh); err != nil {
				return stats, fmt.Errorf("refresh %s: %w", sum.ID, err)
			}
			stats.Upserted++
			continue
		}

		batch = append(batch, doc)
		if len(batch) >= indexBatchSize {
			if err := s.searcher.Index(ctx, batch); err != nil {
				return stats, fmt.Errorf("index items: %w", err)
			}
			stats.Upserted += len(batch)
			batch = batch[:0]
		}
	}
	if err := s.searcher.Index(ctx, batch); err != nil {
		return stats, fmt.Errorf("index items: %w", err)
	}
	stats.Upserted += len(batch)

	var stale []string
	for id := range indexed {
		if _, ok := seen[id]; !ok {
			stale = append(stale, id)
		}
	}
	if err := s.points.Delete(ctx, stale); err != nil {
		return stats, fmt.Errorf("delete stale items: %w", err)
	}
	stats.Deleted = len(stale)

	return stats, nil
}

// RunSyncLoop syncs immediately and then every interval until ctx is cancelled.
func (s *Service) RunSyncLoop(ctx context.Context, interval time.Duration, logger *zap.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		start := time.Now()
		stats, err := s.Sync(ctx)
		if err != nil && ctx.Err() == nil {
			logger.Error("Catalog sync failed", zap.Error(err))
		} else if err == nil {
			logger.Info("Catalog sync finished",
				zap.Int("seen", stats.Seen), zap.Int("upserted", stats.Upserted),
				zap.Int("deleted", stats.Deleted), zap.Duration("duration", time.Since(start)))
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
