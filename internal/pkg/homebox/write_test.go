package homebox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, mux *http.ServeMux) *Client {
	t.Helper()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c, err := New(Config{URL: srv.URL, APIKey: "key"})
	require.NoError(t, err)
	return c
}

func TestUpdateEntityKeepsUnchangedFields(t *testing.T) {
	current := map[string]any{
		"id": "i1", "name": "Rice", "description": "Basmati", "notes": "top shelf", "quantity": 3.0,
		"purchasePrice": 4.2, "insured": true, "locationId": "elsewhere",
		"fields": []any{
			map[string]any{"name": "EAN", "type": "text", "textValue": "123"},
			map[string]any{"name": "Calories", "type": "number", "numberValue": 350.0},
		},
		"purchaseDate": "2026-03-01", "warrantyExpires": "2028-03-01", "lifetimeWarranty": true,
		"entityType": map[string]any{"id": "type-item", "isLocation": false},
		"parent":     map[string]any{"id": "pantry"},
		"tags":       []any{map[string]any{"id": "t1"}, map[string]any{"id": "t2"}},
		"createdAt":  "2026-01-01T00:00:00Z",
	}

	var put map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/entities/{id}", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(current)
	})
	mux.HandleFunc("PUT /api/v1/entities/{id}", func(w http.ResponseWriter, r *http.Request) {
		put = nil
		require.NoError(t, json.NewDecoder(r.Body).Decode(&put))
		_ = json.NewEncoder(w).Encode(Entity{EntitySummary: EntitySummary{ID: "i1", Name: put["name"].(string)}})
	})
	c := newTestClient(t, mux)

	name := "Jasmine rice"
	e, err := c.UpdateEntity(context.Background(), "i1", EntityChanges{Name: &name})
	require.NoError(t, err)
	assert.Equal(t, "Jasmine rice", e.Name)

	assert.Equal(t, "i1", put["id"])
	assert.Equal(t, "Jasmine rice", put["name"])
	assert.Equal(t, "Basmati", put["description"])
	assert.Equal(t, "top shelf", put["notes"])
	assert.InDelta(t, 3.0, put["quantity"], 0)
	assert.InDelta(t, 4.2, put["purchasePrice"], 0)
	assert.Equal(t, true, put["insured"])
	assert.Equal(t, "elsewhere", put["locationId"])
	assert.Equal(t, "type-item", put["entityTypeId"])
	assert.Equal(t, "pantry", put["parentId"])
	assert.Equal(t, []any{"t1", "t2"}, put["tagIds"])
	assert.Equal(t, "2026-03-01", put["purchaseDate"])
	assert.Equal(t, "2028-03-01", put["warrantyExpires"])
	assert.Equal(t, true, put["lifetimeWarranty"])
	require.Len(t, put["fields"], 2)
	assert.InDelta(t, 350.0, put["fields"].([]any)[1].(map[string]any)["numberValue"], 0)
	assert.NotContains(t, put, "createdAt")
	assert.NotContains(t, put, "tags")

	// Moving drops the old location override; [] clears the tags.
	cellar := "cellar"
	_, err = c.UpdateEntity(context.Background(), "i1", EntityChanges{ParentID: &cellar, TagIDs: []string{}})
	require.NoError(t, err)
	assert.Equal(t, "cellar", put["parentId"])
	assert.NotContains(t, put, "locationId")
	assert.Equal(t, []any{}, put["tagIds"])

	// An empty parent moves to the top level.
	top := ""
	_, err = c.UpdateEntity(context.Background(), "i1", EntityChanges{ParentID: &top})
	require.NoError(t, err)
	assert.NotContains(t, put, "parentId")
}

func TestUpdateTag(t *testing.T) {
	var put map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/tags/{id}", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(Tag{ID: "t1", Name: "Pantry", Description: "Food", Color: "#fff", Icon: "mdi-food", ParentID: "root"})
	})
	mux.HandleFunc("PUT /api/v1/tags/{id}", func(w http.ResponseWriter, r *http.Request) {
		put = nil
		require.NoError(t, json.NewDecoder(r.Body).Decode(&put))
		_ = json.NewEncoder(w).Encode(Tag{ID: "t1", Name: put["name"].(string)})
	})
	c := newTestClient(t, mux)

	color := "#4caf50"
	_, err := c.UpdateTag(context.Background(), "t1", TagChanges{Color: &color})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"id": "t1", "name": "Pantry", "description": "Food", "color": "#4caf50", "icon": "mdi-food", "parentId": "root"}, put)

	top := ""
	_, err = c.UpdateTag(context.Background(), "t1", TagChanges{ParentID: &top})
	require.NoError(t, err)
	assert.NotContains(t, put, "parentId")
}
