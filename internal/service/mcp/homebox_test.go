package mcp

import (
	"context"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/homebox"
	"github.com/xBlaz3kx/homebox-analytics/internal/service/catalog"
	"github.com/xBlaz3kx/homebox-analytics/internal/service/ledger"
)

type fakeInventory struct {
	fakeHomebox
	entities  map[string]*homebox.Entity
	tree      []homebox.TreeNode
	created   []homebox.EntityCreate
	changes   map[string]homebox.EntityChanges
	deleted   []string
	tags      []homebox.TagCreate
	createQty float64
	createErr error
}

func newFakeInventory() *fakeInventory {
	loc := &homebox.EntityType{ID: "type-loc", IsLocation: true}
	return &fakeInventory{
		entities: map[string]*homebox.Entity{
			"pantry": {EntitySummary: homebox.EntitySummary{ID: "pantry", Name: "Pantry"}, EntityType: loc},
			"shelf":  {EntitySummary: homebox.EntitySummary{ID: "shelf", Name: "Shelf"}, EntityType: loc},
			"rice":   {EntitySummary: homebox.EntitySummary{ID: "rice", Name: "Rice"}, EntityType: &homebox.EntityType{ID: "type-item"}},
		},
		tree: []homebox.TreeNode{{ID: "pantry", Name: "Pantry", Type: "location", Children: []homebox.TreeNode{
			{ID: "rice", Name: "Rice", Type: "item"},
		}}, {ID: "shelf", Name: "Shelf", Type: "location"}},
		changes: map[string]homebox.EntityChanges{},
	}
}

func (f *fakeInventory) GetEntity(_ context.Context, id string) (*homebox.Entity, error) {
	e, ok := f.entities[id]
	if !ok {
		return nil, homebox.ErrNotFound
	}
	return e, nil
}

func (f *fakeInventory) ListEntityTypes(context.Context) ([]homebox.EntityType, error) {
	return []homebox.EntityType{{ID: "type-item"}, {ID: "type-loc", IsLocation: true}}, nil
}

func (f *fakeInventory) LocationTree(context.Context, bool) ([]homebox.TreeNode, error) {
	return f.tree, nil
}

func (f *fakeInventory) CreateEntity(_ context.Context, in homebox.EntityCreate) (*homebox.Entity, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.created = append(f.created, in)
	return &homebox.Entity{EntitySummary: homebox.EntitySummary{ID: "new", Name: in.Name, Quantity: f.createQty}}, nil
}

func (f *fakeInventory) UpdateEntity(_ context.Context, id string, ch homebox.EntityChanges) (*homebox.Entity, error) {
	f.changes[id] = ch
	return f.entities[id], nil
}

func (f *fakeInventory) DeleteEntity(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return nil
}

func (f *fakeInventory) CreateTag(_ context.Context, in homebox.TagCreate) (*homebox.Tag, error) {
	f.tags = append(f.tags, in)
	return &homebox.Tag{ID: "t-new", Name: in.Name}, nil
}

func (f *fakeInventory) UpdateTag(_ context.Context, id string, ch homebox.TagChanges) (*homebox.Tag, error) {
	return &homebox.Tag{ID: id, Name: *ch.Name}, nil
}

func (f *fakeInventory) DeleteTag(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return nil
}

type fakeCodeLinks struct{ deleted []string }

func (f *fakeCodeLinks) ListCodes(_ context.Context, itemID string) ([]catalog.CodeLink, error) {
	return []catalog.CodeLink{{ID: "l1", ItemID: itemID}, {ID: "l2", ItemID: itemID}}, nil
}

func (f *fakeCodeLinks) DeleteCode(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return nil
}

type homeboxFixture struct {
	fixture
	inv   *fakeInventory
	codes *fakeCodeLinks
}

func newHomeboxFixture(t *testing.T) *homeboxFixture {
	t.Helper()
	f := &homeboxFixture{inv: newFakeInventory(), codes: &fakeCodeLinks{}}
	f.ledger = &fakeLedger{}

	srv, err := NewHomeboxServer(Config{Version: "test"}, HomeboxDeps{Homebox: f.inv, Ledger: f.ledger, Codes: f.codes}, zap.NewNop())
	require.NoError(t, err)

	ctx := context.Background()
	serverT, clientT := sdk.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, serverT, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ss.Close() })

	f.session, err = sdk.NewClient(&sdk.Implementation{Name: "test"}, nil).Connect(ctx, clientT, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.session.Close() })
	return f
}

func TestHomeboxServerInfo(t *testing.T) {
	f := newHomeboxFixture(t)
	assert.Contains(t, f.session.InitializeResult().Instructions, "list_locations")

	tools, err := f.session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	names := map[string]*sdk.Tool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = tool
		assert.NotEmpty(t, tool.Description, tool.Name)
	}
	assert.Len(t, names, 13)
	assert.True(t, names["list_locations"].Annotations.ReadOnlyHint)
	assert.False(t, *names["create_item"].Annotations.DestructiveHint)
	for _, name := range []string{"delete_item", "delete_location", "delete_tag"} {
		assert.True(t, *names[name].Annotations.DestructiveHint, name)
	}
}

func TestCreateItemRecordsStartingQuantity(t *testing.T) {
	f := newHomeboxFixture(t)
	f.inv.createQty = 1 // Homebox's own default

	var out createItemOutput
	res := f.call(t, "create_item", map[string]any{"name": "Coffee", "location_id": "pantry", "tag_ids": []string{"t1"}, "quantity": 4}, &out)
	require.False(t, res.IsError, errorText(res))

	require.Len(t, f.inv.created, 1)
	assert.Equal(t, homebox.EntityCreate{Name: "Coffee", ParentID: "pantry", TagIDs: []string{"t1"}}, f.inv.created[0])
	require.Len(t, f.ledger.events, 1)
	assert.Equal(t, ledger.EventInput{ItemID: "new", Type: ledger.EventAdjust, Quantity: 3, Note: "Initial stock"}, f.ledger.events[0])
	assert.NotNil(t, out.InitialStock)
	assert.Empty(t, out.Warning)
}

func TestCreateItemReportsFailedStockEvent(t *testing.T) {
	f := newHomeboxFixture(t)
	f.ledger.err = ledger.ErrNotFound

	var out createItemOutput
	res := f.call(t, "create_item", map[string]any{"name": "Coffee", "location_id": "pantry", "quantity": 2}, &out)
	require.False(t, res.IsError, "the item exists, so the call must not fail")
	assert.Equal(t, "new", out.Item.ID)
	assert.Contains(t, out.Warning, "record_event")
}

func TestCreateItemWithoutQuantityRecordsNothing(t *testing.T) {
	f := newHomeboxFixture(t)
	res := f.call(t, "create_item", map[string]any{"name": "Coffee", "location_id": "pantry"}, nil)
	require.False(t, res.IsError, errorText(res))
	assert.Empty(t, f.ledger.events)
}

func TestCreateItemSurfacesHomeboxRejection(t *testing.T) {
	f := newHomeboxFixture(t)
	f.inv.createErr = &homebox.APIError{StatusCode: 422, Body: `{"error":"invalid parent"}`}
	res := f.call(t, "create_item", map[string]any{"name": "Coffee", "location_id": "nope"}, nil)
	require.True(t, res.IsError)
	assert.Contains(t, errorText(res), "invalid parent")
}

func TestUpdateItem(t *testing.T) {
	f := newHomeboxFixture(t)
	res := f.call(t, "update_item", map[string]any{"item_id": "rice", "name": "Jasmine rice", "location_id": "shelf", "tag_ids": []string{}}, nil)
	require.False(t, res.IsError, errorText(res))

	ch := f.inv.changes["rice"]
	assert.Equal(t, "Jasmine rice", *ch.Name)
	assert.Equal(t, "shelf", *ch.ParentID)
	assert.NotNil(t, ch.TagIDs, "[] clears the tags")
	assert.Nil(t, ch.Description)

	res = f.call(t, "update_item", map[string]any{"item_id": "pantry", "name": "x"}, nil)
	require.True(t, res.IsError)
	assert.Contains(t, errorText(res), "is a location")
}

func TestDeleteItemRemovesCodeLinks(t *testing.T) {
	f := newHomeboxFixture(t)
	var out deletedOutput
	res := f.call(t, "delete_item", map[string]any{"item_id": "rice"}, &out)
	require.False(t, res.IsError, errorText(res))
	assert.True(t, out.Deleted)
	assert.Equal(t, []string{"rice"}, f.inv.deleted)
	assert.Equal(t, []string{"l1", "l2"}, f.codes.deleted)
}

func TestDeleteLocation(t *testing.T) {
	f := newHomeboxFixture(t)

	res := f.call(t, "delete_location", map[string]any{"location_id": "pantry"}, nil)
	require.True(t, res.IsError)
	assert.Contains(t, errorText(res), "still contains 1")

	res = f.call(t, "delete_location", map[string]any{"location_id": "rice"}, nil)
	require.True(t, res.IsError)
	assert.Contains(t, errorText(res), "not a location")
	assert.Empty(t, f.inv.deleted)

	res = f.call(t, "delete_location", map[string]any{"location_id": "shelf"}, nil)
	require.False(t, res.IsError, errorText(res))
	assert.Equal(t, []string{"shelf"}, f.inv.deleted)
}

func TestCreateLocationUsesLocationType(t *testing.T) {
	f := newHomeboxFixture(t)
	res := f.call(t, "create_location", map[string]any{"name": "Cellar", "parent_id": "pantry"}, nil)
	require.False(t, res.IsError, errorText(res))
	assert.Equal(t, homebox.EntityCreate{Name: "Cellar", EntityTypeID: "type-loc", ParentID: "pantry"}, f.inv.created[0])

	res = f.call(t, "update_location", map[string]any{"location_id": "shelf", "parent_id": "shelf"}, nil)
	require.True(t, res.IsError)
}

func TestTags(t *testing.T) {
	f := newHomeboxFixture(t)

	var created tagOutput
	res := f.call(t, "create_tag", map[string]any{"name": "Snacks", "color": "#ff8800"}, &created)
	require.False(t, res.IsError, errorText(res))
	assert.Equal(t, "t-new", created.Tag.ID)
	assert.Equal(t, homebox.TagCreate{Name: "Snacks", Color: "#ff8800"}, f.inv.tags[0])

	res = f.call(t, "update_tag", map[string]any{"tag_id": "t1", "name": "Food"}, nil)
	require.False(t, res.IsError, errorText(res))

	res = f.call(t, "delete_tag", map[string]any{"tag_id": "t1"}, nil)
	require.False(t, res.IsError, errorText(res))
	assert.Equal(t, []string{"t1"}, f.inv.deleted)
}

func TestListLocationsFlattensTree(t *testing.T) {
	f := newHomeboxFixture(t)
	var out listLocationsOutput
	res := f.call(t, "list_locations", map[string]any{"with_items": true}, &out)
	require.False(t, res.IsError, errorText(res))
	assert.Equal(t, []locationEntry{
		{ID: "pantry", Name: "Pantry", Type: "location", Path: "Pantry"},
		{ID: "rice", Name: "Rice", Type: "item", ParentID: "pantry", Path: "Pantry / Rice"},
		{ID: "shelf", Name: "Shelf", Type: "location", Path: "Shelf"},
	}, out.Locations)
}
