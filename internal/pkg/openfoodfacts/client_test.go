package openfoodfacts

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL, UserAgent: "test/1.0", Timeout: time.Second})
	require.NoError(t, err)
	return c
}

func TestProduct(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		// The API redirects to the sister database that has the product.
		if r.URL.Path != "/beauty" {
			assert.Equal(t, "/api/v3.6/product/8076800195057", r.URL.Path)
			assert.Equal(t, "all", r.URL.Query().Get("product_type"))
			http.Redirect(w, r, "/beauty", http.StatusFound)
			return
		}
		assert.Equal(t, "test/1.0", r.UserAgent())
		_, _ = w.Write([]byte(`{"status":"success","product":{"product_name":" Spaghetti n.5 ","brands":"Barilla, Other",
			"quantity":"500 g","categories_tags":["en:pastas","en:dry-pastas","sl:testenine"]}}`))
	})

	p, err := c.Product(context.Background(), "8076800195057")
	require.NoError(t, err)
	assert.Equal(t, &Product{
		Name: "Spaghetti n.5", Brand: "Barilla", Quantity: "500 g", Categories: []string{"pastas", "dry pastas"},
	}, p)
}

func TestProductNotFoundIsRemembered(t *testing.T) {
	tests := map[string]http.HandlerFunc{
		"missing": http.NotFound,
		"unnamed": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"product":{"brands":"X"}}`)) },
	}
	for name, respond := range tests {
		t.Run(name, func(t *testing.T) {
			calls := 0
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				respond(w, r)
			})
			for range 2 {
				_, err := c.Product(context.Background(), "1")
				require.ErrorIs(t, err, ErrNotFound)
			}
			assert.Equal(t, 1, calls)

			c.notFound["1"] = time.Now().Add(-notFoundTTL)
			_, err := c.Product(context.Background(), "1")
			require.ErrorIs(t, err, ErrNotFound)
			assert.Equal(t, 2, calls)
		})
	}
}

func TestProductRateLimitAndServerErrors(t *testing.T) {
	calls := 0
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	for range requestBurst + 2 {
		_, err := c.Product(context.Background(), "1")
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrNotFound)
	}
	assert.Equal(t, requestBurst, calls)
}
