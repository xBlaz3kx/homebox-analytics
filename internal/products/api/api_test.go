package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"github.com/xBlaz3kx/homebox-analytics/internal/products"
)

type fakeProducts struct {
	Products
	query products.Query
	err   error
}

func (f *fakeProducts) Search(_ context.Context, q products.Query) (products.Result, error) {
	f.query = q
	return products.Result{}, f.err
}

func (f *fakeProducts) UpsertProducts(context.Context, string, []products.Input) error { return f.err }

func TestHandler(t *testing.T) {
	tests := []struct {
		name, method, target, body string
		err                        error
		status                     int
	}{
		{"search", http.MethodGet, "/api/v1/products/search?q=rice", "", nil, http.StatusOK},
		{"bad limit", http.MethodGet, "/api/v1/products/search?q=rice&limit=0", "", nil, http.StatusBadRequest},
		{"limit is not a number", http.MethodGet, "/api/v1/products/search?q=rice&limit=x", "", nil, http.StatusBadRequest},
		{"empty query", http.MethodGet, "/api/v1/products/search", "", products.ErrEmptyQuery, http.StatusBadRequest},
		{"internal error is hidden", http.MethodGet, "/api/v1/products/search?q=rice", "", errors.New("secret"), http.StatusInternalServerError},
		{"id is not a UUID", http.MethodGet, "/api/v1/products/77", "", nil, http.StatusBadRequest},
		{"unknown field", http.MethodPost, "/api/v1/sources/lidl/products", `{"items":[]}`, nil, http.StatusBadRequest},
		{"invalid product", http.MethodPost, "/api/v1/sources/lidl/products", `{"products":[]}`, &products.ValidationError{Msg: "x"}, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := NewHandler(&fakeProducts{err: tt.err}, nil, zap.NewNop())
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.target, strings.NewReader(tt.body)))
			assert.Equal(t, tt.status, rec.Code)
			assert.NotContains(t, rec.Body.String(), "secret")
		})
	}
}

func TestSearchPassesQuery(t *testing.T) {
	f := &fakeProducts{}
	NewHandler(f, nil, zap.NewNop()).ServeHTTP(httptest.NewRecorder(),
		httptest.NewRequest(http.MethodGet, "/api/v1/products/search?code=1&vendor=Lidl&q=rice&source=homebox,lidl&source=spar&limit=3", nil))
	assert.Equal(t, products.Query{Code: "1", Vendor: "Lidl", Text: "rice", Sources: []string{"homebox", "lidl", "spar"}, Limit: 3}, f.query)
}
