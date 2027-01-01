package products

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/template"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.uber.org/zap"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/observability"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/search"
)

//go:embed templates/*.tmpl
var templates embed.FS

var documentTmpl = template.Must(template.New("document.tmpl").
	Funcs(template.FuncMap{"join": strings.Join}).
	ParseFS(templates, "templates/document.tmpl"))

const (
	fieldContentHash = "content_hash"
	fieldSources     = "sources"
	// syncBatchSize is the number of records or products a sync reads and writes at a time.
	syncBatchSize = 100
)

// KeywordFields are the payload fields that need a keyword index for filtering.
var KeywordFields = []string{fieldSources}

// document renders the searchable text of a product. The hash tells when it must be indexed again.
func (s *Service) document(p Product) (search.Document, error) {
	var text bytes.Buffer
	if err := documentTmpl.Execute(&text, p); err != nil {
		return search.Document{}, fmt.Errorf("render product %s: %w", p.ID, err)
	}

	sources := []any{}
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%s", s.cfg.EmbeddingModel, text.String())
	for _, r := range p.Records {
		if !slices.Contains(sources, any(r.Source)) {
			sources = append(sources, r.Source)
			_, _ = fmt.Fprintf(h, "\x00%s", r.Source)
		}
	}
	return search.Document{
		ID:   p.ID,
		Text: text.String(),
		Payload: map[string]any{
			fieldContentHash: hex.EncodeToString(h.Sum(nil)),
			fieldSources:     sources,
		},
	}, nil
}

// StartSync syncs the given polled sources, or all of them when none are given, in the background
// and in parallel. A source that is already syncing isn't started again. Results are logged.
func (s *Service) StartSync(names []string) error {
	selected, err := s.selectSources(names)
	if err != nil {
		return err
	}

	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if err := s.background.Err(); err != nil {
		return fmt.Errorf("service is stopping: %w", err)
	}

	if len(s.sources) == 0 {
		s.jobs.Go(func() { s.syncWithoutSource(s.background) })
	}
	for _, src := range selected {
		if s.syncing[src.Name()] {
			continue
		}
		s.syncing[src.Name()] = true
		s.jobs.Go(func() { s.syncSource(s.background, src) })
	}
	return nil
}

// Close stops background syncs and waits for them to end.
func (s *Service) Close() {
	s.syncMu.Lock()
	s.stop()
	s.syncMu.Unlock()
	s.jobs.Wait()
}

func (s *Service) syncSource(ctx context.Context, src Source) {
	stats, err := s.sync(ctx, src)

	s.syncMu.Lock()
	delete(s.syncing, src.Name())
	s.syncMu.Unlock()

	logger := s.logger.With(zap.String("source", src.Name()))
	switch {
	case err == nil:
		logger.Info("Source sync finished",
			zap.Int("records_saved", stats.RecordsSaved), zap.Int("records_deleted", stats.RecordsDeleted),
			zap.Int("products", stats.Products), zap.Int("indexed", stats.Indexed))
	case ctx.Err() == nil:
		logger.Error("Source sync failed", zap.Error(err))
	}
}

// syncWithoutSource keeps the index in order when no source is polled.
func (s *Service) syncWithoutSource(ctx context.Context) {
	var stats SyncStats
	if err := s.syncIndex(ctx, &stats); err != nil && ctx.Err() == nil {
		s.logger.Error("Index sync failed", zap.Error(err))
	}
}

// sync reads one source and then makes the index match the stored products. That also repairs
// writes that could not be indexed, and re-embeds everything after a change of embedding model, so
// it happens even when the source fails.
func (s *Service) sync(ctx context.Context, src Source) (stats SyncStats, err error) {
	ctx, span := tracer.Start(ctx, "products.Sync")
	span.SetAttributes(attribute.String("source", src.Name()))
	defer func() {
		span.SetAttributes(
			attribute.Int("records.saved", stats.RecordsSaved), attribute.Int("records.deleted", stats.RecordsDeleted),
			attribute.Int("products", stats.Products), attribute.Int("indexed", stats.Indexed), attribute.Int("unindexed", stats.Unindexed))
		observability.End(span, &err)
	}()

	pullErr := s.pull(ctx, src, &stats)
	return stats, errors.Join(pullErr, s.syncIndex(ctx, &stats))
}

func (s *Service) selectSources(names []string) ([]Source, error) {
	if len(names) == 0 {
		return s.sources, nil
	}
	var selected []Source
	for _, name := range names {
		i := slices.IndexFunc(s.sources, func(src Source) bool { return src.Name() == name })
		if i < 0 {
			return nil, &ValidationError{fmt.Sprintf("source %q can't be synced", name)}
		}
		if !slices.Contains(selected, s.sources[i]) {
			selected = append(selected, s.sources[i])
		}
	}
	return selected, nil
}

func (s *Service) pull(ctx context.Context, src Source, stats *SyncStats) error {
	known, err := s.repo.Versions(ctx, src.Name())
	if err != nil {
		return fmt.Errorf("list stored records: %w", err)
	}
	refs, err := src.List(ctx)
	if err != nil {
		return err
	}

	var changed []RecordRef
	for _, ref := range refs {
		if version, ok := known[ref.ExternalID]; !ok || version != ref.Version {
			changed = append(changed, ref)
		}
		delete(known, ref.ExternalID)
	}

	// Each batch is saved on its own, so a failure keeps the ones before it.
	for batch := range slices.Chunk(changed, syncBatchSize) {
		records, err := src.Get(ctx, batch)
		if err != nil {
			return err
		}
		if _, err := s.repo.Save(ctx, records); err != nil {
			return fmt.Errorf("save records: %w", err)
		}
		stats.RecordsSaved += len(records)
	}
	for batch := range slices.Chunk(slices.Collect(maps.Keys(known)), syncBatchSize) {
		if _, err := s.repo.Delete(ctx, src.Name(), batch); err != nil {
			return fmt.Errorf("delete records: %w", err)
		}
		stats.RecordsDeleted += len(batch)
	}
	return nil
}

func (s *Service) syncIndex(ctx context.Context, stats *SyncStats) error {
	// Parallel runs would embed the same products twice.
	s.indexMu.Lock()
	defer s.indexMu.Unlock()

	// The index is read first, so a product created meanwhile is indexed twice instead of deleted.
	points, err := s.points.Scroll(ctx, nil)
	if err != nil {
		return fmt.Errorf("scroll index: %w", err)
	}
	indexed := make(map[string]any, len(points))
	for _, p := range points {
		indexed[p.ID] = p.Payload[fieldContentHash]
	}

	for after := ""; ; {
		page, err := s.repo.ListPage(ctx, after, syncBatchSize)
		if err != nil {
			return fmt.Errorf("list products: %w", err)
		}
		if len(page) == 0 {
			break
		}
		after = page[len(page)-1].ID
		stats.Products += len(page)

		var docs []search.Document
		for _, p := range page {
			doc, err := s.document(p)
			if err != nil {
				return err
			}
			if indexed[p.ID] != doc.Payload[fieldContentHash] {
				docs = append(docs, doc)
			}
			delete(indexed, p.ID)
		}
		if len(docs) == 0 {
			continue
		}
		if err := s.searcher.Index(ctx, docs); err != nil {
			return fmt.Errorf("index products: %w", err)
		}
		stats.Indexed += len(docs)
	}

	for batch := range slices.Chunk(slices.Collect(maps.Keys(indexed)), syncBatchSize) {
		if err := s.points.Delete(ctx, batch); err != nil {
			return fmt.Errorf("delete stale products: %w", err)
		}
		stats.Unindexed += len(batch)
	}
	return nil
}

// reindex updates the index after a write to the given products, some of which may be gone. They
// are stored already and the next sync retries, so a failure is only logged.
func (s *Service) reindex(ctx context.Context, ids []string) {
	err := func() error {
		list, err := s.repo.List(ctx, ids)
		if err != nil {
			return err
		}
		gone := slices.Clone(ids)
		var docs []search.Document
		for _, p := range list {
			doc, err := s.document(p)
			if err != nil {
				return err
			}
			docs = append(docs, doc)
			gone = slices.DeleteFunc(gone, func(id string) bool { return id == p.ID })
		}
		if len(docs) > 0 {
			if err := s.searcher.Index(ctx, docs); err != nil {
				return err
			}
		}
		if len(gone) > 0 {
			return s.points.Delete(ctx, gone)
		}
		return nil
	}()
	if err != nil {
		s.logger.Warn("Search index is behind until the next sync", zap.Strings("products", ids), zap.Error(err))
	}
}

// RunSyncLoop starts a sync of every source immediately and then every interval until ctx is cancelled.
func (s *Service) RunSyncLoop(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if err := s.StartSync(nil); err != nil && ctx.Err() == nil {
			s.logger.Error("Sync not started", zap.Error(err))
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
