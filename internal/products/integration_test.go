//go:build integration

package products_test

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	tcqdrant "github.com/testcontainers/testcontainers-go/modules/qdrant"
	"github.com/testcontainers/testcontainers-go/wait"
	"go.uber.org/zap"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/database"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/homebox"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/openfoodfacts"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/qdrant"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/search"
	"github.com/xBlaz3kx/homebox-analytics/internal/products"
	"github.com/xBlaz3kx/homebox-analytics/internal/products/api"
)

// wordEmbedder hashes words into a fixed-size vector, so texts sharing words are similar.
type wordEmbedder struct{}

func (wordEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v := make([]float32, 64)
		for _, tok := range search.NewEncoder().Tokens(t) {
			h := fnv.New32a()
			_, _ = h.Write([]byte(tok))
			v[h.Sum32()%64]++
		}
		v[63] += 0.01 // avoid zero vectors
		out[i] = v
	}
	return out, nil
}

// memoryHomebox lists entities from memory.
type memoryHomebox map[string]*homebox.Entity

func (m memoryHomebox) ListAllEntities(context.Context, []string) ([]homebox.EntitySummary, error) {
	var out []homebox.EntitySummary
	for _, e := range m {
		out = append(out, e.EntitySummary)
	}
	return out, nil
}

func (m memoryHomebox) GetEntity(_ context.Context, id string) (*homebox.Entity, error) {
	return m[id], nil
}

func TestEndToEnd(t *testing.T) {
	ctx := context.Background()

	pg, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithDatabase("hba"), tcpostgres.WithUsername("hba"), tcpostgres.WithPassword("hba"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(time.Minute)))
	require.NoError(t, err)
	testcontainers.CleanupContainer(t, pg)
	qd, err := tcqdrant.Run(ctx, "qdrant/qdrant:v1.15.5")
	require.NoError(t, err)
	testcontainers.CleanupContainer(t, qd)

	dsn, err := pg.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	pool, err := database.Connect(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	// Both services can share one database.
	require.NoError(t, database.Migrate(ctx, pool))
	require.NoError(t, products.Migrate(ctx, pool))

	endpoint, err := qd.GRPCEndpoint(ctx)
	require.NoError(t, err)
	host, portStr, err := net.SplitHostPort(endpoint)
	require.NoError(t, err)
	port, _ := strconv.Atoi(portStr)
	index, err := qdrant.New(qdrant.Config{Host: host, Port: port, Collection: "products"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = index.Close() })
	require.NoError(t, index.EnsureCollection(ctx, 64, products.KeywordFields))

	const (
		spaghetti = "8076800195057"
		soap      = "4006381333931"
	)
	off := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, soap) {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"product":{"product_name":"Dish soap lemon","brands":"Fairy","quantity":"450 ml","categories_tags":["en:cleaning"]}}`))
	}))
	t.Cleanup(off.Close)
	public, err := openfoodfacts.New(openfoodfacts.Config{BaseURL: off.URL, UserAgent: "test"})
	require.NoError(t, err)

	hb := memoryHomebox{
		"hb-1": {
			EntitySummary: homebox.EntitySummary{ID: "hb-1", Name: "Spaghetti", UpdatedAt: time.Now()},
			Fields:        []homebox.Field{{Name: "EAN", TextValue: spaghetti}},
		},
		"hb-2": {EntitySummary: homebox.EntitySummary{ID: "hb-2", Name: "Basmati rice", UpdatedAt: time.Now()}},
	}
	source := products.NewHomeboxSource(hb, []string{"EAN"})
	svc := products.NewService(products.Config{EmbeddingModel: "words", MinSimilarity: 0.3, MinMargin: 0.03, Limits: products.SearchLimits{Default: 5, Max: 50}},
		products.NewPostgresRepository(pool), search.NewHybridSearch(wordEmbedder{}, search.NewEncoder(), index), index,
		[]products.Source{source}, public, zap.NewNop())
	t.Cleanup(svc.Close)
	handler := api.NewHandler(svc, nil, zap.NewNop())

	call := func(method, target, body string, status int, out any) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(method, target, strings.NewReader(body)))
		require.Equal(t, status, rec.Code, rec.Body.String())
		if out != nil {
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), out))
		}
	}
	find := func(query string) products.Result {
		t.Helper()
		var res products.Result
		call(http.MethodGet, "/api/v1/products/search?"+query, "", http.StatusOK, &res)
		return res
	}
	sync := func() products.SyncStats {
		t.Helper()
		stats, err := svc.SyncSource(ctx, source)
		require.NoError(t, err)
		return stats
	}

	assert.Equal(t, products.SyncStats{RecordsSaved: 2, Products: 2, Indexed: 2}, sync())
	assert.Equal(t, products.SyncStats{Products: 2}, sync(), "nothing changed")

	call(http.MethodPost, "/api/v1/sync?source=homebox", "", http.StatusAccepted, nil)
	svc.WaitForSyncs()
	call(http.MethodPost, "/api/v1/sync?source=homebox,lidl", "", http.StatusBadRequest, nil)

	// A store supplies the same spaghetti under its own name. Both records become one product.
	call(http.MethodPost, "/api/v1/sources/lidl/products", `{"products":[
		{"external_id":"77","name":"BARILLA SPAG 0,5KG","codes":[{"value":"`+spaghetti+`"},{"value":"art-77","vendor":"Lidl"}]},
		{"external_id":"78","name":"Oat milk","codes":[{"value":"art-78","vendor":"Lidl"}]}]}`, http.StatusOK, nil)
	res := find("code=" + spaghetti)
	require.Len(t, res.Products, 1)
	pasta := res.Products[0]
	assert.Equal(t, "Spaghetti", pasta.Name)
	require.Len(t, pasta.Records, 2)
	assert.Equal(t, "hb-1", pasta.Records[0].ExternalID)

	// The store's code and the store's name lead to the Homebox item too.
	assert.Equal(t, pasta.ID, find("code=ART-77&vendor=LIDL").Products[0].ID)
	assert.NotEqual(t, products.MatchExact, find("code=ART-77&vendor=Spar").MatchType)
	res = find("q=barilla+spag+500g")
	assert.Equal(t, products.MatchHybrid, res.MatchType)
	assert.Equal(t, pasta.ID, res.Products[0].ID)

	// Limited to Homebox, the store's other product is left out.
	for _, m := range find("q=oat+milk&source=homebox").Products {
		assert.NotEqual(t, "Oat milk", m.Name)
	}
	assert.Equal(t, "Oat milk", find("q=oat+milk").Products[0].Name)
	assert.Equal(t, "Oat milk", find("q=oat+milk&source=homebox,lidl").Products[0].Name)

	// An unknown barcode comes from the public catalog and is then found by name.
	assert.Equal(t, "Dish soap lemon", find("code=" + soap).Products[0].Name)
	assert.Equal(t, "Dish soap lemon", find("q=lemon+soap").Products[0].Name)

	// Adding its barcode to a Homebox item links the two.
	hb["hb-2"].Name, hb["hb-2"].UpdatedAt = "Dishwashing liquid", time.Now().Add(time.Second)
	hb["hb-2"].Fields = []homebox.Field{{Name: "EAN", TextValue: soap}}
	stats := sync()
	assert.Equal(t, 1, stats.RecordsSaved)
	assert.Equal(t, 3, stats.Products)
	res = find("code=" + soap)
	assert.Equal(t, "Dishwashing liquid", res.Products[0].Name)
	assert.Len(t, res.Products[0].Records, 2)

	// Removing the barcode splits them again.
	hb["hb-2"].Fields, hb["hb-2"].UpdatedAt = nil, time.Now().Add(2*time.Second)
	assert.Equal(t, 4, sync().Products)
	assert.Len(t, find("code=" + soap).Products[0].Records, 1)

	// A product stays while another source has it.
	delete(hb, "hb-1")
	assert.Equal(t, 1, sync().RecordsDeleted)
	res = find("code=" + spaghetti)
	assert.Equal(t, "BARILLA SPAG 0,5KG", res.Products[0].Name)
	call(http.MethodGet, "/api/v1/products/"+res.Products[0].ID, "", http.StatusOK, nil)
	call(http.MethodDelete, "/api/v1/sources/lidl/products/77", "", http.StatusNoContent, nil)
	call(http.MethodDelete, "/api/v1/sources/lidl/products/77", "", http.StatusNotFound, nil)
	assert.Equal(t, products.MatchNone, find("code="+spaghetti).MatchType)
	call(http.MethodGet, "/api/v1/products/"+res.Products[0].ID, "", http.StatusNotFound, nil)
	assert.Equal(t, 0, sync().Unindexed, "writes keep the index up to date")

	// More items than fit in one batch, in pairs that share a barcode across batches.
	before := sync().Products
	for i := range 250 {
		id := "bulk-" + strconv.Itoa(i)
		hb[id] = &homebox.Entity{
			EntitySummary: homebox.EntitySummary{ID: id, Name: "Bulk item " + strconv.Itoa(i), UpdatedAt: time.Now()},
			PurchaseFrom:  "Lidl",
			Fields:        []homebox.Field{{Name: "EAN", TextValue: "bulk-" + strconv.Itoa(i%125)}},
		}
	}
	stats = sync()
	assert.Equal(t, 250, stats.RecordsSaved)
	assert.Equal(t, before+125, stats.Products)
	assert.Equal(t, 125, stats.Indexed)
	assert.Equal(t, products.SyncStats{Products: before + 125}, sync())
	for i := range 250 {
		delete(hb, "bulk-"+strconv.Itoa(i))
	}
	stats = sync()
	assert.Equal(t, 250, stats.RecordsDeleted)
	assert.Equal(t, 125, stats.Unindexed)
	assert.Equal(t, before, stats.Products)
}
