package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/homebox"
	"github.com/xBlaz3kx/homebox-analytics/internal/service/catalog"
	"github.com/xBlaz3kx/homebox-analytics/internal/service/ledger"
)

// Inventory is the part of the Homebox client the Homebox server uses.
type Inventory interface {
	Homebox
	ListEntityTypes(ctx context.Context) ([]homebox.EntityType, error)
	LocationTree(ctx context.Context, withItems bool) ([]homebox.TreeNode, error)
	CreateEntity(ctx context.Context, in homebox.EntityCreate) (*homebox.Entity, error)
	UpdateEntity(ctx context.Context, id string, ch homebox.EntityChanges) (*homebox.Entity, error)
	DeleteEntity(ctx context.Context, id string) error
	CreateTag(ctx context.Context, in homebox.TagCreate) (*homebox.Tag, error)
	UpdateTag(ctx context.Context, id string, ch homebox.TagChanges) (*homebox.Tag, error)
	DeleteTag(ctx context.Context, id string) error
}

// StockRecorder records the starting quantity of new items, so it shows up in the stock history.
type StockRecorder interface {
	RecordEvent(ctx context.Context, in ledger.EventInput) (*ledger.Event, error)
}

// CodeLinks removes the product code links of deleted items.
type CodeLinks interface {
	ListCodes(ctx context.Context, itemID string) ([]catalog.CodeLink, error)
	DeleteCode(ctx context.Context, id string) error
}

type HomeboxDeps struct {
	Homebox Inventory
	Ledger  StockRecorder
	Codes   CodeLinks
}

type homeboxServer struct {
	base
	deps HomeboxDeps
}

// NewHomeboxServer builds the MCP server for creating, editing and deleting Homebox items,
// locations and tags.
func NewHomeboxServer(cfg Config, deps HomeboxDeps, logger *zap.Logger) (*sdk.Server, error) {
	texts, err := renderTemplates("templates/homebox", nil)
	if err != nil {
		return nil, err
	}

	srv := sdk.NewServer(&sdk.Implementation{Name: "homebox-analytics-homebox", Version: cfg.Version}, &sdk.ServerOptions{
		Instructions: texts["instructions"],
	})
	srv.AddReceivingMiddleware(tracing())

	m := &homeboxServer{base: base{logger: logger}, deps: deps}
	if err := m.register(srv, texts); err != nil {
		return nil, err
	}
	return srv, nil
}

// NewHomeboxHandler serves the Homebox server over stateless Streamable HTTP.
func NewHomeboxHandler(cfg Config, deps HomeboxDeps, logger *zap.Logger) (http.Handler, error) {
	srv, err := NewHomeboxServer(cfg, deps, logger)
	if err != nil {
		return nil, err
	}
	return streamableHandler(srv), nil
}

func (m *homeboxServer) register(srv *sdk.Server, texts map[string]string) error {
	regs := []func() error{
		func() error {
			return addTool(m, srv, texts, toolSpec{name: "search_items", title: "Search items"}, m.searchItems)
		},
		func() error {
			return addTool(m, srv, texts, toolSpec{name: "get_item", title: "Get item"}, m.getItem)
		},
		func() error {
			return addTool(m, srv, texts, toolSpec{name: "create_item", title: "Create item", kind: write}, m.createItem)
		},
		func() error {
			return addTool(m, srv, texts, toolSpec{name: "update_item", title: "Update item", kind: write}, m.updateItem)
		},
		func() error {
			return addTool(m, srv, texts, toolSpec{name: "delete_item", title: "Delete item", kind: destructive}, m.deleteItem)
		},
		func() error {
			return addTool(m, srv, texts, toolSpec{name: "list_locations", title: "List locations"}, m.listLocations)
		},
		func() error {
			return addTool(m, srv, texts, toolSpec{name: "create_location", title: "Create location", kind: write}, m.createLocation)
		},
		func() error {
			return addTool(m, srv, texts, toolSpec{name: "update_location", title: "Update location", kind: write}, m.updateLocation)
		},
		func() error {
			return addTool(m, srv, texts, toolSpec{name: "delete_location", title: "Delete location", kind: destructive}, m.deleteLocation)
		},
		func() error {
			return addTool(m, srv, texts, toolSpec{name: "list_tags", title: "List tags"}, m.listTags)
		},
		func() error {
			return addTool(m, srv, texts, toolSpec{name: "create_tag", title: "Create tag", kind: write}, m.createTag)
		},
		func() error {
			return addTool(m, srv, texts, toolSpec{name: "update_tag", title: "Update tag", kind: write}, m.updateTag)
		},
		func() error {
			return addTool(m, srv, texts, toolSpec{name: "delete_tag", title: "Delete tag", kind: destructive}, m.deleteTag)
		},
	}
	for _, reg := range regs {
		if err := reg(); err != nil {
			return err
		}
	}
	return nil
}

// --- Items ---

func (m *homeboxServer) searchItems(ctx context.Context, in searchItemsInput) (searchItemsOutput, error) {
	return searchItems(ctx, m.deps.Homebox, in)
}

func (m *homeboxServer) getItem(ctx context.Context, in itemIDInput) (itemOutput, error) {
	item, err := m.deps.Homebox.GetEntity(ctx, in.ItemID)
	if err != nil {
		return itemOutput{}, err
	}
	return itemOutput{Item: item}, nil
}

func (m *homeboxServer) createItem(ctx context.Context, in createItemInput) (createItemOutput, error) {
	if in.Name == "" || in.LocationID == "" {
		return createItemOutput{}, &inputError{"name and location_id are required"}
	}
	if in.Quantity != nil && *in.Quantity < 0 {
		return createItemOutput{}, &inputError{"quantity must not be negative"}
	}

	item, err := m.deps.Homebox.CreateEntity(ctx, homebox.EntityCreate{
		Name: in.Name, Description: in.Description, ParentID: in.LocationID, TagIDs: in.TagIDs,
		Manufacturer: in.Manufacturer, ModelNumber: in.ModelNumber,
	})
	if err != nil {
		return createItemOutput{}, err
	}
	out := createItemOutput{Item: item}
	if in.Quantity == nil || *in.Quantity == item.Quantity {
		return out, nil
	}

	// The item exists now, so a failed stock event is reported instead of failing the call;
	// a retry would create a duplicate.
	ev, err := m.deps.Ledger.RecordEvent(ctx, ledger.EventInput{
		ItemID: item.ID, Type: ledger.EventAdjust, Quantity: *in.Quantity - item.Quantity, Note: "Initial stock",
	})
	if err != nil {
		out.Warning = fmt.Sprintf("item created, but the starting quantity was not recorded (%v); use record_event to set it", m.toolError("create_item", err))
		return out, nil
	}
	out.InitialStock = ev
	out.Item.Quantity = ev.QuantityAfter
	return out, nil
}

func (m *homeboxServer) updateItem(ctx context.Context, in updateItemInput) (itemOutput, error) {
	if err := m.requireKind(ctx, in.ItemID, false); err != nil {
		return itemOutput{}, err
	}
	item, err := m.deps.Homebox.UpdateEntity(ctx, in.ItemID, homebox.EntityChanges{
		Name: in.Name, Description: in.Description, Notes: in.Notes, Manufacturer: in.Manufacturer,
		ModelNumber: in.ModelNumber, SerialNumber: in.SerialNumber, PurchaseFrom: in.PurchaseFrom,
		ParentID: in.LocationID, TagIDs: in.TagIDs, Archived: in.Archived,
	})
	if err != nil {
		return itemOutput{}, err
	}
	return itemOutput{Item: item}, nil
}

func (m *homeboxServer) deleteItem(ctx context.Context, in itemIDInput) (deletedOutput, error) {
	if err := m.requireKind(ctx, in.ItemID, false); err != nil {
		return deletedOutput{}, err
	}
	if err := m.requireEmpty(ctx, in.ItemID); err != nil {
		return deletedOutput{}, err
	}
	if err := m.deps.Homebox.DeleteEntity(ctx, in.ItemID); err != nil {
		return deletedOutput{}, err
	}

	// Stale links would resolve scans to an item that no longer exists.
	codes, err := m.deps.Codes.ListCodes(ctx, in.ItemID)
	if err != nil {
		m.logger.Warn("List code links of deleted item", zap.String("item_id", in.ItemID), zap.Error(err))
	}
	for _, c := range codes {
		if err := m.deps.Codes.DeleteCode(ctx, c.ID); err != nil {
			m.logger.Warn("Delete code link of deleted item", zap.String("item_id", in.ItemID), zap.String("code_id", c.ID), zap.Error(err))
		}
	}
	return deletedOutput{Deleted: true}, nil
}

// --- Locations ---

func (m *homeboxServer) listLocations(ctx context.Context, in listLocationsInput) (listLocationsOutput, error) {
	tree, err := m.deps.Homebox.LocationTree(ctx, in.WithItems)
	if err != nil {
		return listLocationsOutput{}, err
	}
	return listLocationsOutput{Locations: nonNil(flattenTree(nil, tree, "", ""))}, nil
}

// flattenTree lists the tree depth-first, so every location comes right before its contents.
func flattenTree(out []locationEntry, nodes []homebox.TreeNode, parentID, parentPath string) []locationEntry {
	for _, n := range nodes {
		path := n.Name
		if parentPath != "" {
			path = parentPath + " / " + n.Name
		}
		out = append(out, locationEntry{ID: n.ID, Name: n.Name, Type: n.Type, ParentID: parentID, Path: path})
		out = flattenTree(out, n.Children, n.ID, path)
	}
	return out
}

func (m *homeboxServer) createLocation(ctx context.Context, in createLocationInput) (itemOutput, error) {
	if in.Name == "" {
		return itemOutput{}, &inputError{"name is required"}
	}
	typeID, err := m.locationType(ctx)
	if err != nil {
		return itemOutput{}, err
	}
	loc, err := m.deps.Homebox.CreateEntity(ctx, homebox.EntityCreate{
		Name: in.Name, Description: in.Description, EntityTypeID: typeID, ParentID: in.ParentID,
	})
	if err != nil {
		return itemOutput{}, err
	}
	return itemOutput{Item: loc}, nil
}

func (m *homeboxServer) updateLocation(ctx context.Context, in updateLocationInput) (itemOutput, error) {
	if err := m.requireKind(ctx, in.LocationID, true); err != nil {
		return itemOutput{}, err
	}
	if in.ParentID != nil && *in.ParentID == in.LocationID {
		return itemOutput{}, &inputError{"a location cannot be its own parent"}
	}
	loc, err := m.deps.Homebox.UpdateEntity(ctx, in.LocationID, homebox.EntityChanges{
		Name: in.Name, Description: in.Description, ParentID: in.ParentID,
	})
	if err != nil {
		return itemOutput{}, err
	}
	return itemOutput{Item: loc}, nil
}

func (m *homeboxServer) deleteLocation(ctx context.Context, in locationIDInput) (deletedOutput, error) {
	if err := m.requireKind(ctx, in.LocationID, true); err != nil {
		return deletedOutput{}, err
	}
	if err := m.requireEmpty(ctx, in.LocationID); err != nil {
		return deletedOutput{}, err
	}
	if err := m.deps.Homebox.DeleteEntity(ctx, in.LocationID); err != nil {
		return deletedOutput{}, err
	}
	return deletedOutput{Deleted: true}, nil
}

// locationType returns the entity type new locations are created with.
func (m *homeboxServer) locationType(ctx context.Context) (string, error) {
	types, err := m.deps.Homebox.ListEntityTypes(ctx)
	if err != nil {
		return "", err
	}
	for _, t := range types {
		if t.IsLocation {
			return t.ID, nil
		}
	}
	return "", errors.New("homebox has no location entity type")
}

// requireKind checks that the entity exists and is a location (or an item), so item tools
// cannot delete or rewrite a location by mistake and vice versa.
func (m *homeboxServer) requireKind(ctx context.Context, id string, location bool) error {
	e, err := m.deps.Homebox.GetEntity(ctx, id)
	if err != nil {
		return err
	}
	isLocation := e.EntityType != nil && e.EntityType.IsLocation
	switch {
	case location && !isLocation:
		return &inputError{fmt.Sprintf("%s is an item, not a location", id)}
	case !location && isLocation:
		return &inputError{fmt.Sprintf("%s is a location, not an item; use the location tools", id)}
	}
	return nil
}

// requireEmpty refuses to delete an entity that still contains locations or items, since
// Homebox would delete or orphan them with it.
func (m *homeboxServer) requireEmpty(ctx context.Context, id string) error {
	tree, err := m.deps.Homebox.LocationTree(ctx, true)
	if err != nil {
		return err
	}
	if node := findNode(tree, id); node != nil && len(node.Children) > 0 {
		return &inputError{fmt.Sprintf("%q still contains %d locations or items; move or delete them first", node.Name, len(node.Children))}
	}
	return nil
}

func findNode(nodes []homebox.TreeNode, id string) *homebox.TreeNode {
	for i := range nodes {
		if nodes[i].ID == id {
			return &nodes[i]
		}
		if n := findNode(nodes[i].Children, id); n != nil {
			return n
		}
	}
	return nil
}

// --- Tags ---

func (m *homeboxServer) listTags(ctx context.Context, _ emptyInput) (listTagsOutput, error) {
	return listTags(ctx, m.deps.Homebox)
}

func (m *homeboxServer) createTag(ctx context.Context, in createTagInput) (tagOutput, error) {
	if in.Name == "" {
		return tagOutput{}, &inputError{"name is required"}
	}
	tag, err := m.deps.Homebox.CreateTag(ctx, homebox.TagCreate{Name: in.Name, Description: in.Description, Color: in.Color, ParentID: in.ParentID})
	if err != nil {
		return tagOutput{}, err
	}
	return tagOutput{Tag: tag}, nil
}

func (m *homeboxServer) updateTag(ctx context.Context, in updateTagInput) (tagOutput, error) {
	if in.ParentID != nil && *in.ParentID == in.TagID {
		return tagOutput{}, &inputError{"a tag cannot be its own parent"}
	}
	tag, err := m.deps.Homebox.UpdateTag(ctx, in.TagID, homebox.TagChanges{
		Name: in.Name, Description: in.Description, Color: in.Color, ParentID: in.ParentID,
	})
	if err != nil {
		return tagOutput{}, err
	}
	return tagOutput{Tag: tag}, nil
}

func (m *homeboxServer) deleteTag(ctx context.Context, in tagIDInput) (deletedOutput, error) {
	if err := m.deps.Homebox.DeleteTag(ctx, in.TagID); err != nil {
		return deletedOutput{}, err
	}
	return deletedOutput{Deleted: true}, nil
}
