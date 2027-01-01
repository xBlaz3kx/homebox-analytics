package products_test

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/homebox"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/openfoodfacts"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/search"
	"github.com/xBlaz3kx/homebox-analytics/internal/products"
	"github.com/xBlaz3kx/homebox-analytics/internal/products/mocks"
)

const spaghettiEAN = "8076800195057"

type deps struct {
	repo     *mocks.MockRepository
	searcher *mocks.MockSearcher
	points   *mocks.MockPointStore
	source   *mocks.MockSource
	public   *mocks.MockPublicCatalog
	svc      *products.Service
}

func newDeps(t *testing.T) deps {
	d := deps{
		repo:     mocks.NewMockRepository(t),
		searcher: mocks.NewMockSearcher(t),
		points:   mocks.NewMockPointStore(t),
		source:   mocks.NewMockSource(t),
		public:   mocks.NewMockPublicCatalog(t),
	}
	d.svc = products.NewService(products.Config{EmbeddingModel: "m", MinSimilarity: 0.75, MinMargin: 0.03, Limits: products.SearchLimits{Default: 5, Max: 50}},
		d.repo, d.searcher, d.points, []products.Source{d.source}, d.public, zap.NewNop())
	t.Cleanup(d.svc.Close)
	return d
}

func product(id string, sources ...string) products.Product {
	p := products.Product{ID: id, Name: id}
	for _, s := range sources {
		p.Records = append(p.Records, products.Record{Source: s, Name: id})
	}
	return p
}

func TestSearchByCode(t *testing.T) {
	tests := []struct {
		name      string
		found     []products.Product
		sources   []string
		match     products.MatchType
		confident bool
	}{
		{"one product", []products.Product{product("a", "homebox")}, nil, products.MatchExact, true},
		{"ambiguous store code", []products.Product{product("a", "x"), product("b", "x")}, nil, products.MatchExact, false},
		{"only products of the source", []products.Product{product("a", "x"), product("b", "homebox")}, []string{"homebox"}, products.MatchExact, true},
		{"any of several sources", []products.Product{product("a", "x"), product("b", "homebox"), product("c", "y")}, []string{"x", "y"}, products.MatchExact, false},
		// Nothing is fetched from the public catalog unless it is one of the sources.
		{"not in the source", []products.Product{product("a", "x")}, []string{"homebox"}, products.MatchNone, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDeps(t)
			d.repo.EXPECT().FindByCode(mock.Anything, mock.Anything).Return(tt.found, nil)

			res, err := d.svc.Search(context.Background(), products.Query{Code: spaghettiEAN, Sources: tt.sources})
			require.NoError(t, err)
			assert.Equal(t, tt.match, res.MatchType)
			assert.Equal(t, tt.confident, res.Confident)
		})
	}
}

func TestSearchUnknownBarcodeIsSavedFromPublicCatalog(t *testing.T) {
	d := newDeps(t)
	saved := product("new", "openfoodfacts")
	d.repo.EXPECT().FindByCode(mock.Anything, mock.Anything).Return(nil, nil).Once()
	d.public.EXPECT().Product(mock.Anything, spaghettiEAN).
		Return(&openfoodfacts.Product{Name: "Spaghetti n.5", Brand: "Barilla", Quantity: "500 g"}, nil)
	d.repo.EXPECT().Save(mock.Anything, mock.MatchedBy(func(r []products.Record) bool {
		return len(r) == 1 && r[0].Source == "openfoodfacts" && r[0].ExternalID == spaghettiEAN && r[0].Codes[0].Value == spaghettiEAN
	})).Return([]string{"new"}, nil)
	d.repo.EXPECT().List(mock.Anything, []string{"new"}).Return([]products.Product{saved}, nil)
	// The product is already saved, so a failure to index it must not fail the search.
	d.searcher.EXPECT().Index(mock.Anything, mock.Anything).Return(errors.New("ollama down"))
	d.repo.EXPECT().FindByCode(mock.Anything, mock.Anything).Return([]products.Product{saved}, nil).Once()

	res, err := d.svc.Search(context.Background(), products.Query{Code: spaghettiEAN, Sources: []string{"homebox", "openfoodfacts"}})
	require.NoError(t, err)
	assert.Equal(t, products.MatchExact, res.MatchType)
	assert.Equal(t, "new", res.Products[0].ID)
}

func TestSearchFallsBackToText(t *testing.T) {
	d := newDeps(t)
	d.repo.EXPECT().FindByCode(mock.Anything, mock.Anything).Return(nil, nil)
	d.public.EXPECT().Product(mock.Anything, mock.Anything).Return(nil, errors.New("timeout"))
	d.searcher.EXPECT().Search(mock.Anything, "barilla spag", (*search.Filter)(nil), 5).
		Return([]search.Hit{{ID: "gone", Similarity: 0.9}, {ID: "a", Similarity: 0.8}, {ID: "b", Similarity: 0.6}}, nil)
	d.repo.EXPECT().List(mock.Anything, []string{"gone", "a", "b"}).Return([]products.Product{product("b"), product("a")}, nil)

	res, err := d.svc.Search(context.Background(), products.Query{Code: spaghettiEAN, Text: "barilla spag"})
	require.NoError(t, err)
	assert.Equal(t, products.MatchHybrid, res.MatchType)
	assert.True(t, res.Confident)
	require.Len(t, res.Products, 2)
	assert.Equal(t, "a", res.Products[0].ID)
}

func TestSearchBarcodeIsNotUsedAsText(t *testing.T) {
	d := newDeps(t)
	d.repo.EXPECT().FindByCode(mock.Anything, mock.Anything).Return(nil, nil)
	d.public.EXPECT().Product(mock.Anything, mock.Anything).Return(nil, openfoodfacts.ErrNotFound).Once()

	res, err := d.svc.Search(context.Background(), products.Query{Code: spaghettiEAN})
	require.NoError(t, err)
	assert.Equal(t, products.MatchNone, res.MatchType)
	assert.Empty(t, res.Products)

	// A number for goods weighed in the store means nothing to the public catalog.
	_, err = d.svc.Search(context.Background(), products.Query{Code: "2001234000000"})
	require.NoError(t, err)

	_, err = d.svc.Search(context.Background(), products.Query{Code: " "})
	require.ErrorIs(t, err, products.ErrEmptyQuery)
}

func TestUpsertProductsRejectsBadInput(t *testing.T) {
	ok := products.Input{ExternalID: "1", Name: "Rice"}
	tests := map[string]struct {
		source string
		in     []products.Input
	}{
		"source filled by the service": {"homebox", []products.Input{ok}},
		"source name":                  {"My Shop", []products.Input{ok}},
		"empty":                        {"lidl", nil},
		"too many":                     {"lidl", make([]products.Input, products.MaxBatch+1)},
		"no name":                      {"lidl", []products.Input{ok, {ExternalID: "2"}}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var invalid *products.ValidationError
			require.ErrorAs(t, newDeps(t).svc.UpsertProducts(context.Background(), tt.source, tt.in), &invalid)
		})
	}
}

func TestSyncKeepsRecordsWhenSourceFails(t *testing.T) {
	d := newDeps(t)
	d.source.EXPECT().Name().Return("homebox")
	d.repo.EXPECT().Versions(mock.Anything, "homebox").Return(map[string]string{"1": "v"}, nil)
	d.source.EXPECT().List(mock.Anything).Return(nil, errors.New("down"))
	// The index is still synced. No record is deleted.
	d.points.EXPECT().Scroll(mock.Anything, mock.Anything).Return([]search.Hit{{ID: "stale"}}, nil)
	d.repo.EXPECT().ListPage(mock.Anything, "", mock.Anything).Return([]products.Product{product("a", "homebox")}, nil)
	d.repo.EXPECT().ListPage(mock.Anything, "a", mock.Anything).Return(nil, nil)
	d.searcher.EXPECT().Index(mock.Anything, mock.Anything).Return(nil)
	d.points.EXPECT().Delete(mock.Anything, []string{"stale"}).Return(nil)

	stats, err := d.svc.SyncSource(context.Background(), d.source)
	require.ErrorContains(t, err, "down")
	assert.Equal(t, products.SyncStats{Products: 1, Indexed: 1, Unindexed: 1}, stats)
}

func TestSyncSourcesInParallel(t *testing.T) {
	repo, points := mocks.NewMockRepository(t), mocks.NewMockPointStore(t)
	slow, fast := mocks.NewMockSource(t), mocks.NewMockSource(t)
	slow.EXPECT().Name().Return("slow")
	fast.EXPECT().Name().Return("fast")
	repo.EXPECT().Versions(mock.Anything, mock.Anything).Return(nil, nil)
	repo.EXPECT().ListPage(mock.Anything, "", mock.Anything).Return(nil, nil)
	points.EXPECT().Scroll(mock.Anything, mock.Anything).Return(nil, nil)
	// The slow source is read once, although it is started twice.
	slow.EXPECT().List(mock.Anything).RunAndReturn(func(ctx context.Context) ([]products.RecordRef, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}).Once()
	var fastRuns atomic.Int32
	fast.EXPECT().List(mock.Anything).RunAndReturn(func(context.Context) ([]products.RecordRef, error) {
		fastRuns.Add(1)
		return nil, nil
	})
	svc := products.NewService(products.Config{}, repo, mocks.NewMockSearcher(t), points,
		[]products.Source{slow, fast}, nil, zap.NewNop())

	// The fast source runs again and again while the slow one is still busy.
	require.Eventually(t, func() bool {
		return svc.StartSync(nil) == nil && fastRuns.Load() >= 2
	}, 5*time.Second, time.Millisecond)

	svc.Close()
	require.Error(t, svc.StartSync(nil))
}

func TestSyncSelectedSources(t *testing.T) {
	repo, points := mocks.NewMockRepository(t), mocks.NewMockPointStore(t)
	homeboxSrc, shop := mocks.NewMockSource(t), mocks.NewMockSource(t)
	homeboxSrc.EXPECT().Name().Return("homebox")
	shop.EXPECT().Name().Return("shop")
	svc := products.NewService(products.Config{}, repo, mocks.NewMockSearcher(t), points,
		[]products.Source{homeboxSrc, shop}, nil, zap.NewNop())
	t.Cleanup(svc.Close)

	// Only the shop is read, and once.
	shop.EXPECT().List(mock.Anything).Return(nil, nil).Once()
	repo.EXPECT().Versions(mock.Anything, "shop").Return(nil, nil)
	points.EXPECT().Scroll(mock.Anything, mock.Anything).Return(nil, nil)
	repo.EXPECT().ListPage(mock.Anything, "", mock.Anything).Return(nil, nil)
	require.NoError(t, svc.StartSync([]string{"shop", "shop"}))
	svc.WaitForSyncs()

	var invalid *products.ValidationError
	require.ErrorAs(t, svc.StartSync([]string{"homebox", "lidl"}), &invalid)
}

func TestSyncSavesInBatches(t *testing.T) {
	d := newDeps(t)
	d.source.EXPECT().Name().Return("homebox")
	refs := make([]products.RecordRef, 251)
	for i := range refs {
		refs[i] = products.RecordRef{ExternalID: strconv.Itoa(i), Version: "v2"}
	}
	d.repo.EXPECT().Versions(mock.Anything, "homebox").Return(map[string]string{"0": "v2", "1": "v1", "gone": "v1"}, nil)
	d.source.EXPECT().List(mock.Anything).Return(refs, nil)
	// 250 records changed. The third batch fails, which keeps the first two.
	var sizes []int
	d.source.EXPECT().Get(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r []products.RecordRef) ([]products.Record, error) {
		sizes = append(sizes, len(r))
		if len(sizes) == 3 {
			return nil, errors.New("down")
		}
		return make([]products.Record, len(r)), nil
	})
	d.repo.EXPECT().Save(mock.Anything, mock.Anything).Return(nil, nil).Twice()
	d.points.EXPECT().Scroll(mock.Anything, mock.Anything).Return(nil, nil)
	d.repo.EXPECT().ListPage(mock.Anything, "", mock.Anything).Return(nil, nil)

	stats, err := d.svc.SyncSource(context.Background(), d.source)
	require.ErrorContains(t, err, "down")
	assert.Equal(t, []int{100, 100, 50}, sizes)
	assert.Equal(t, products.SyncStats{RecordsSaved: 200}, stats)
}

func TestHomeboxSource(t *testing.T) {
	updated := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	item := homebox.EntitySummary{ID: "1", Name: "Spaghetti", UpdatedAt: updated, Tags: []homebox.Tag{{Name: "Food"}}}
	hb := mocks.NewMockHomebox(t)
	hb.EXPECT().ListAllEntities(mock.Anything, mock.Anything).
		Return([]homebox.EntitySummary{item, {ID: "2", Name: "Old", Archived: true}}, nil)
	hb.EXPECT().GetEntity(mock.Anything, "1").Return(&homebox.Entity{
		EntitySummary: item, Manufacturer: "Barilla", PurchaseFrom: "Lidl", SerialNumber: "S1",
		Fields: []homebox.Field{{Name: "ean", TextValue: spaghettiEAN + "; SKU-1"}, {Name: "Note", TextValue: "x"}},
	}, nil).Once()

	src := products.NewHomeboxSource(hb, []string{"EAN"})
	refs, err := src.List(context.Background())
	require.NoError(t, err)
	require.Len(t, refs, 1, "archived items are left out")
	assert.Equal(t, "1", refs[0].ExternalID)

	// An item deleted after it was listed is skipped.
	hb.EXPECT().GetEntity(mock.Anything, "deleted").Return(nil, homebox.ErrNotFound)
	records, err := src.Get(context.Background(), append(refs, products.RecordRef{ExternalID: "deleted"}))
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Equal(t, refs[0].Version, records[0].Version)
	assert.Equal(t, "Barilla", records[0].Brand)
	assert.Equal(t, []string{"Food"}, records[0].Categories)
	require.Len(t, records[0].Codes, 2)
	assert.Empty(t, records[0].Codes[0].Vendor)
	assert.Equal(t, "Lidl", records[0].Codes[1].Vendor)
}
