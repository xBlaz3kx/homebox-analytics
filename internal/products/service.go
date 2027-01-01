package products

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.uber.org/zap"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/barcode"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/observability"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/openfoodfacts"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/search"
)

var tracer = otel.Tracer("github.com/xBlaz3kx/homebox-analytics/internal/products")

// MaxBatch is the most records one call can send.
const MaxBatch = 500

// SearchLimits bounds the number of products a search returns.
type SearchLimits struct {
	// Default applies when a search doesn't ask for a number.
	Default int
	Max     int
}

func (l SearchLimits) apply(requested int) int {
	if requested <= 0 {
		requested = l.Default
	}
	return min(requested, l.Max)
}

// Source is polled for its records.
type Source interface {
	Name() string
	// List returns every record the source has. Stored records missing from it are deleted.
	List(ctx context.Context) ([]RecordRef, error)
	// Get returns the content of the given records. Records that are gone are left out.
	Get(ctx context.Context, refs []RecordRef) ([]Record, error)
}

// PublicCatalog looks up barcodes that no source has supplied.
type PublicCatalog interface {
	Product(ctx context.Context, code string) (*openfoodfacts.Product, error)
}

// Searcher indexes documents and runs hybrid queries.
type Searcher interface {
	Index(ctx context.Context, docs []search.Document) error
	Search(ctx context.Context, text string, filter *search.Filter, limit int) ([]search.Hit, error)
}

// PointStore gives direct access to indexed points.
type PointStore interface {
	Scroll(ctx context.Context, filter *search.Filter) ([]search.Hit, error)
	Delete(ctx context.Context, ids []string) error
}

type Config struct {
	EmbeddingModel string
	// MinSimilarity and MinMargin decide when a text match is confident.
	MinSimilarity float64
	MinMargin     float64
	Limits        SearchLimits
}

type Service struct {
	cfg      Config
	repo     Repository
	searcher Searcher
	points   PointStore
	sources  []Source
	public   PublicCatalog
	logger   *zap.Logger

	// background is the context of syncs, which outlive the request that starts them.
	background context.Context
	stop       context.CancelFunc
	jobs       sync.WaitGroup

	// syncMu guards syncing, the names of sources being synced, and the start of jobs.
	syncMu  sync.Mutex
	syncing map[string]bool
	// indexMu lets one sync at a time compare the index with the stored products.
	indexMu sync.Mutex
}

// NewService creates the service, which must be closed. public may be nil, in which case unknown
// barcodes stay unknown.
func NewService(cfg Config, repo Repository, searcher Searcher, points PointStore, sources []Source, public PublicCatalog, logger *zap.Logger) *Service {
	background, stop := context.WithCancel(context.Background())
	return &Service{
		cfg: cfg, repo: repo, searcher: searcher, points: points, sources: sources, public: public, logger: logger,
		background: background, stop: stop, syncing: map[string]bool{},
	}
}

// Search finds products by code, then by text. A barcode that no source has is looked up in the
// public catalog and saved, so the next search finds it locally.
func (s *Service) Search(ctx context.Context, q Query) (res Result, err error) {
	ctx, span := tracer.Start(ctx, "products.Search")
	defer func() {
		span.SetAttributes(attribute.String("match_type", string(res.MatchType)),
			attribute.Bool("confident", res.Confident), attribute.Int("products", len(res.Products)))
		observability.End(span, &err)
	}()

	text := strings.TrimSpace(q.Text)
	code := normalizeCode(q.Code, q.Vendor)
	if code.Value == "" && text == "" {
		return Result{}, ErrEmptyQuery
	}
	q.Limit = s.cfg.Limits.apply(q.Limit)

	res = Result{MatchType: MatchNone, Products: []Match{}}
	if code.Value != "" {
		res.Code = &code
		found, err := s.findByCode(ctx, code, q.Sources)
		if err != nil {
			return Result{}, err
		}
		if len(found) > 0 {
			res.MatchType, res.Confident = MatchExact, len(found) == 1
			for _, p := range found[:min(len(found), q.Limit)] {
				res.Products = append(res.Products, Match{Product: p, Score: 1})
			}
			return res, nil
		}
		// A store code may appear in a product's text, e.g. as a model number. A barcode's digits
		// would only match unrelated products.
		if text == "" && code.Type == barcode.TypeOther {
			text = q.Code
		}
	}
	if text == "" {
		return res, nil
	}

	matches, err := s.searchText(ctx, text, q.Sources, q.Limit)
	if err != nil || len(matches) == 0 {
		return res, err
	}
	res.MatchType, res.Products = MatchHybrid, matches
	top := matches[0].Similarity
	res.Confident = top >= s.cfg.MinSimilarity && (len(matches) == 1 || top-matches[1].Similarity >= s.cfg.MinMargin)
	return res, nil
}

func (s *Service) findByCode(ctx context.Context, code Code, sources []string) ([]Product, error) {
	found, err := s.findStoredCode(ctx, code, sources)
	if err != nil || len(found) > 0 {
		return found, err
	}
	wanted := len(sources) == 0 || slices.Contains(sources, SourceOpenFoodFacts)
	if s.public == nil || !wanted || !code.global() {
		return nil, nil
	}

	public, err := s.public.Product(ctx, code.Value)
	switch {
	case errors.Is(err, openfoodfacts.ErrNotFound):
		return nil, nil
	case err != nil:
		// The public catalog is optional, so its failure must not fail the search.
		s.logger.Warn("Public catalog lookup failed", zap.String("code", code.Value), zap.Error(err))
		return nil, nil
	}
	in := Input{
		ExternalID: code.Value, Name: public.Name, Brand: public.Brand, Size: public.Quantity,
		Categories: public.Categories, Codes: []CodeInput{{Value: code.Value}},
	}
	if public.GenericName != public.Name {
		in.Description = public.GenericName
	}
	if err := s.save(ctx, SourceOpenFoodFacts, []Input{in}); err != nil {
		return nil, err
	}
	return s.findStoredCode(ctx, code, sources)
}

func (s *Service) findStoredCode(ctx context.Context, code Code, sources []string) ([]Product, error) {
	found, err := s.repo.FindByCode(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("find code: %w", err)
	}
	return slices.DeleteFunc(found, func(p Product) bool { return !p.inSources(sources) }), nil
}

func (s *Service) searchText(ctx context.Context, text string, sources []string, limit int) ([]Match, error) {
	var filter *search.Filter
	if len(sources) > 0 {
		filter = &search.Filter{Field: fieldSources, Any: sources}
	}
	hits, err := s.searcher.Search(ctx, text, filter, limit)
	if err != nil {
		return nil, fmt.Errorf("hybrid search: %w", err)
	}
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.ID
	}
	list, err := s.repo.List(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load products: %w", err)
	}
	byID := make(map[string]Product, len(list))
	for _, p := range list {
		byID[p.ID] = p
	}

	matches := []Match{}
	for _, h := range hits {
		// A deleted product can stay in the index until the next sync.
		if p, ok := byID[h.ID]; ok {
			matches = append(matches, Match{Product: p, Score: h.Score, Similarity: h.Similarity})
		}
	}
	return matches, nil
}

func (s *Service) Get(ctx context.Context, id string) (*Product, error) {
	list, err := s.repo.List(ctx, []string{id})
	switch {
	case err != nil:
		return nil, err
	case len(list) == 0:
		return nil, fmt.Errorf("product %s: %w", id, ErrNotFound)
	default:
		return &list[0], nil
	}
}

// UpsertProducts creates or replaces records of a source. Either all of them are saved or none.
func (s *Service) UpsertProducts(ctx context.Context, source string, in []Input) (err error) {
	ctx, span := tracer.Start(ctx, "products.UpsertProducts")
	span.SetAttributes(attribute.String("source", source), attribute.Int("records", len(in)))
	defer observability.End(span, &err)

	if err := checkWritableSource(source); err != nil {
		return err
	}
	if len(in) == 0 || len(in) > MaxBatch {
		return &ValidationError{fmt.Sprintf("send between 1 and %d products", MaxBatch)}
	}
	return s.save(ctx, source, in)
}

func (s *Service) save(ctx context.Context, source string, in []Input) error {
	records := make([]Record, len(in))
	for i, item := range in {
		r, err := item.record(source)
		if err != nil {
			return fmt.Errorf("products[%d]: %w", i, err)
		}
		records[i] = r
	}
	changed, err := s.repo.Save(ctx, records)
	if err != nil {
		return fmt.Errorf("save records: %w", err)
	}
	s.reindex(ctx, changed)
	return nil
}

// DeleteProduct deletes one record of a source. The product stays while another source has it.
func (s *Service) DeleteProduct(ctx context.Context, source, externalID string) (err error) {
	ctx, span := tracer.Start(ctx, "products.DeleteProduct")
	span.SetAttributes(attribute.String("source", source))
	defer observability.End(span, &err)

	if err := checkWritableSource(source); err != nil {
		return err
	}
	changed, err := s.repo.Delete(ctx, source, []string{externalID})
	switch {
	case err != nil:
		return fmt.Errorf("delete record: %w", err)
	case len(changed) == 0:
		return fmt.Errorf("record %s/%s: %w", source, externalID, ErrNotFound)
	}
	s.reindex(ctx, changed)
	return nil
}
