package homebox

import "time"

type Tag struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Color       string `json:"color,omitempty"`
	Icon        string `json:"icon,omitempty"`
	ParentID    string `json:"parentId"`
}

// TagCreate creates a tag.
type TagCreate struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Color       string `json:"color,omitempty"`
	ParentID    string `json:"parentId,omitempty"`
}

type EntityRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type EntitySummary struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	AssetID     string  `json:"assetId"`
	Quantity    float64 `json:"quantity"`
	Archived    bool    `json:"archived"`
	Tags        []Tag   `json:"tags"`
	// PurchasePrice is per unit, in the currency of the Homebox group.
	PurchasePrice float64   `json:"purchasePrice"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

type Field struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Type         string `json:"type"`
	TextValue    string `json:"textValue"`
	NumberValue  int    `json:"numberValue"`
	BooleanValue bool   `json:"booleanValue"`
}

type Entity struct {
	EntitySummary
	Manufacturer string      `json:"manufacturer"`
	ModelNumber  string      `json:"modelNumber"`
	SerialNumber string      `json:"serialNumber"`
	PurchaseFrom string      `json:"purchaseFrom"`
	Notes        string      `json:"notes"`
	Location     *EntityRef  `json:"location"`
	Parent       *EntityRef  `json:"parent"`
	EntityType   *EntityType `json:"entityType"`
	Fields       []Field     `json:"fields"`
}

type EntityPage struct {
	Items    []EntitySummary `json:"items"`
	Page     int             `json:"page"`
	PageSize int             `json:"pageSize"`
	Total    int             `json:"total"`
}

// TagIDs returns the IDs of the entity's tags.
func (e EntitySummary) TagIDs() []string {
	ids := make([]string, len(e.Tags))
	for i, t := range e.Tags {
		ids[i] = t.ID
	}
	return ids
}

// EntityType classifies entities; locations are entities whose type has IsLocation set.
type EntityType struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsLocation bool   `json:"isLocation"`
}

// TreeNode is a node of the location tree. Type is "location" or "item".
type TreeNode struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Type     string     `json:"type"`
	Children []TreeNode `json:"children"`
}

// EntityCreate creates an item or, with a location entity type, a location.
type EntityCreate struct {
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	EntityTypeID string `json:"entityTypeId,omitempty"`
	// ParentID is the location (or containing item) the entity lives in.
	ParentID     string   `json:"parentId,omitempty"`
	TagIDs       []string `json:"tagIds,omitempty"`
	Quantity     float64  `json:"quantity"`
	Manufacturer string   `json:"manufacturer,omitempty"`
	ModelNumber  string   `json:"modelNumber,omitempty"`
}

// EntityChanges is a partial entity update; nil fields keep their current value. An empty
// ParentID moves the entity to the top level.
type EntityChanges struct {
	Name         *string
	Description  *string
	Notes        *string
	Manufacturer *string
	ModelNumber  *string
	SerialNumber *string
	PurchaseFrom *string
	ParentID     *string
	// TagIDs replaces all tags when non-nil.
	TagIDs   []string
	Archived *bool
}

// TagChanges is a partial tag update; nil fields keep their current value. An empty ParentID
// makes it a top-level tag.
type TagChanges struct {
	Name        *string
	Description *string
	Color       *string
	ParentID    *string
}
