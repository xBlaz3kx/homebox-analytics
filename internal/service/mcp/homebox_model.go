package mcp

import (
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/homebox"
	"github.com/xBlaz3kx/homebox-analytics/internal/service/ledger"
)

// Tool inputs and outputs of the Homebox server. Optional pointer fields distinguish "leave
// unchanged" (omitted) from "set to empty".

type itemOutput struct {
	Item *homebox.Entity `json:"item"`
}

type deletedOutput struct {
	Deleted bool `json:"deleted"`
}

// --- Items ---

type createItemInput struct {
	Name         string   `json:"name" jsonschema:"item name"`
	LocationID   string   `json:"location_id" jsonschema:"ID of the location (or container item) the item is in, from list_locations"`
	Description  string   `json:"description,omitempty" jsonschema:"short description"`
	TagIDs       []string `json:"tag_ids,omitempty" jsonschema:"tag IDs, from list_tags"`
	Quantity     *float64 `json:"quantity,omitempty" jsonschema:"starting quantity; recorded in the stock history"`
	Manufacturer string   `json:"manufacturer,omitempty" jsonschema:"manufacturer or brand"`
	ModelNumber  string   `json:"model_number,omitempty" jsonschema:"model number"`
}

type createItemOutput struct {
	Item *homebox.Entity `json:"item"`
	// InitialStock is the event that set the starting quantity.
	InitialStock *ledger.Event `json:"initial_stock,omitempty"`
	Warning      string        `json:"warning,omitempty"`
}

type updateItemInput struct {
	ItemID       string   `json:"item_id" jsonschema:"Homebox item ID"`
	Name         *string  `json:"name,omitempty" jsonschema:"new name"`
	Description  *string  `json:"description,omitempty" jsonschema:"new description"`
	Notes        *string  `json:"notes,omitempty" jsonschema:"new notes"`
	Manufacturer *string  `json:"manufacturer,omitempty" jsonschema:"new manufacturer or brand"`
	ModelNumber  *string  `json:"model_number,omitempty" jsonschema:"new model number"`
	SerialNumber *string  `json:"serial_number,omitempty" jsonschema:"new serial number"`
	PurchaseFrom *string  `json:"purchase_from,omitempty" jsonschema:"store it was bought from"`
	LocationID   *string  `json:"location_id,omitempty" jsonschema:"move the item to this location (or container item)"`
	TagIDs       []string `json:"tag_ids,omitempty" jsonschema:"replaces all tags of the item; pass the complete list, [] removes all"`
	Archived     *bool    `json:"archived,omitempty" jsonschema:"archive or unarchive the item"`
}

// --- Locations ---

type listLocationsInput struct {
	WithItems bool `json:"with_items,omitempty" jsonschema:"include the items in each location"`
}

// locationEntry is a flattened node of the location tree.
type locationEntry struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	ParentID string `json:"parent_id,omitempty"`
	// Path is the full path, e.g. "Kitchen / Pantry / Top shelf".
	Path string `json:"path"`
}

type listLocationsOutput struct {
	Locations []locationEntry `json:"locations"`
}

type locationIDInput struct {
	LocationID string `json:"location_id" jsonschema:"Homebox location ID"`
}

type createLocationInput struct {
	Name        string `json:"name" jsonschema:"location name"`
	Description string `json:"description,omitempty" jsonschema:"short description"`
	ParentID    string `json:"parent_id,omitempty" jsonschema:"ID of the enclosing location; omit for a top-level location"`
}

type updateLocationInput struct {
	LocationID  string  `json:"location_id" jsonschema:"Homebox location ID"`
	Name        *string `json:"name,omitempty" jsonschema:"new name"`
	Description *string `json:"description,omitempty" jsonschema:"new description"`
	ParentID    *string `json:"parent_id,omitempty" jsonschema:"move under this location; empty string makes it top-level"`
}

// --- Tags ---

type tagIDInput struct {
	TagID string `json:"tag_id" jsonschema:"Homebox tag ID"`
}

type tagOutput struct {
	Tag *homebox.Tag `json:"tag"`
}

type createTagInput struct {
	Name        string `json:"name" jsonschema:"tag name"`
	Description string `json:"description,omitempty" jsonschema:"short description"`
	Color       string `json:"color,omitempty" jsonschema:"hex color, e.g. #4caf50"`
	ParentID    string `json:"parent_id,omitempty" jsonschema:"ID of the parent tag; omit for a top-level tag"`
}

type updateTagInput struct {
	TagID       string  `json:"tag_id" jsonschema:"Homebox tag ID"`
	Name        *string `json:"name,omitempty" jsonschema:"new name"`
	Description *string `json:"description,omitempty" jsonschema:"new description"`
	Color       *string `json:"color,omitempty" jsonschema:"new hex color"`
	ParentID    *string `json:"parent_id,omitempty" jsonschema:"move under this tag; empty string makes it top-level"`
}
