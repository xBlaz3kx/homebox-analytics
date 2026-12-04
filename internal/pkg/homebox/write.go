package homebox

import (
	"context"
	"net/http"
	"net/url"
)

// entityUpdate is Homebox's EntityUpdate. PUT replaces the whole entity, so every field is sent;
// fields missing here would be reset on each update.
type entityUpdate struct {
	ID                       string   `json:"id"`
	Name                     string   `json:"name"`
	Description              string   `json:"description"`
	Notes                    string   `json:"notes"`
	Quantity                 float64  `json:"quantity"`
	Archived                 bool     `json:"archived"`
	AssetID                  string   `json:"assetId"`
	Insured                  bool     `json:"insured"`
	EntityTypeID             string   `json:"entityTypeId,omitempty"`
	ParentID                 *string  `json:"parentId,omitempty"`
	LocationID               *string  `json:"locationId,omitempty"`
	TagIDs                   []string `json:"tagIds"`
	Fields                   []Field  `json:"fields"`
	Manufacturer             string   `json:"manufacturer"`
	ModelNumber              string   `json:"modelNumber"`
	SerialNumber             string   `json:"serialNumber"`
	PurchaseDate             string   `json:"purchaseDate"`
	PurchaseFrom             string   `json:"purchaseFrom"`
	PurchasePrice            float64  `json:"purchasePrice"`
	SoldDate                 string   `json:"soldDate"`
	SoldNotes                string   `json:"soldNotes"`
	SoldPrice                float64  `json:"soldPrice"`
	SoldTo                   string   `json:"soldTo"`
	LifetimeWarranty         bool     `json:"lifetimeWarranty"`
	WarrantyDetails          string   `json:"warrantyDetails"`
	WarrantyExpires          string   `json:"warrantyExpires"`
	SyncChildEntityLocations bool     `json:"syncChildEntityLocations"`
}

// entityState is an EntityOut as far as an update needs it: the fields EntityUpdate shares by
// name, plus the edges it takes as IDs.
type entityState struct {
	entityUpdate
	EntityType *EntityRef `json:"entityType"`
	Parent     *EntityRef `json:"parent"`
	Tags       []Tag      `json:"tags"`
}

// ListEntityTypes returns all entity types, including the location types.
func (c *Client) ListEntityTypes(ctx context.Context) ([]EntityType, error) {
	var types []EntityType
	if err := c.do(ctx, http.MethodGet, "/api/v1/entity-types", nil, nil, &types, true); err != nil {
		return nil, err
	}
	return types, nil
}

// LocationTree returns the location hierarchy, with the items in each location when withItems is set.
func (c *Client) LocationTree(ctx context.Context, withItems bool) ([]TreeNode, error) {
	q := url.Values{}
	if withItems {
		q.Set("withItems", "true")
	}
	var tree []TreeNode
	if err := c.do(ctx, http.MethodGet, "/api/v1/entities/tree", q, nil, &tree, true); err != nil {
		return nil, err
	}
	return tree, nil
}

func (c *Client) CreateEntity(ctx context.Context, in EntityCreate) (*Entity, error) {
	var e Entity
	if err := c.do(ctx, http.MethodPost, "/api/v1/entities", nil, in, &e, true); err != nil {
		return nil, err
	}
	return &e, nil
}

// UpdateEntity reads the entity and writes it back with the changes applied.
func (c *Client) UpdateEntity(ctx context.Context, id string, ch EntityChanges) (*Entity, error) {
	path := "/api/v1/entities/" + url.PathEscape(id)

	var cur entityState
	if err := c.do(ctx, http.MethodGet, path, nil, nil, &cur, true); err != nil {
		return nil, err
	}

	body := cur.entityUpdate
	body.ID = id
	if cur.EntityType != nil {
		body.EntityTypeID = cur.EntityType.ID
	}
	if cur.Parent != nil {
		body.ParentID = &cur.Parent.ID
	}
	body.TagIDs = make([]string, len(cur.Tags))
	for i, t := range cur.Tags {
		body.TagIDs[i] = t.ID
	}

	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&body.Name, ch.Name)
	set(&body.Description, ch.Description)
	set(&body.Notes, ch.Notes)
	set(&body.Manufacturer, ch.Manufacturer)
	set(&body.ModelNumber, ch.ModelNumber)
	set(&body.SerialNumber, ch.SerialNumber)
	set(&body.PurchaseFrom, ch.PurchaseFrom)
	if ch.ParentID != nil {
		body.ParentID = optional(*ch.ParentID)
		// A location override only applies to the old parent.
		body.LocationID = nil
	}
	if ch.TagIDs != nil {
		body.TagIDs = ch.TagIDs
	}
	if ch.Archived != nil {
		body.Archived = *ch.Archived
	}

	var e Entity
	if err := c.do(ctx, http.MethodPut, path, nil, body, &e, true); err != nil {
		return nil, err
	}
	return &e, nil
}

func (c *Client) DeleteEntity(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/entities/"+url.PathEscape(id), nil, nil, nil, true)
}

func (c *Client) GetTag(ctx context.Context, id string) (*Tag, error) {
	var t Tag
	if err := c.do(ctx, http.MethodGet, "/api/v1/tags/"+url.PathEscape(id), nil, nil, &t, true); err != nil {
		return nil, err
	}
	return &t, nil
}

func (c *Client) CreateTag(ctx context.Context, in TagCreate) (*Tag, error) {
	var t Tag
	if err := c.do(ctx, http.MethodPost, "/api/v1/tags", nil, in, &t, true); err != nil {
		return nil, err
	}
	return &t, nil
}

// UpdateTag reads the tag and writes it back with the changes applied.
func (c *Client) UpdateTag(ctx context.Context, id string, ch TagChanges) (*Tag, error) {
	cur, err := c.GetTag(ctx, id)
	if err != nil {
		return nil, err
	}
	body := struct {
		ID          string  `json:"id"`
		Name        string  `json:"name"`
		Description string  `json:"description"`
		Color       string  `json:"color"`
		Icon        string  `json:"icon"`
		ParentID    *string `json:"parentId,omitempty"`
	}{ID: id, Name: cur.Name, Description: cur.Description, Color: cur.Color, Icon: cur.Icon, ParentID: optional(cur.ParentID)}
	if ch.Name != nil {
		body.Name = *ch.Name
	}
	if ch.Description != nil {
		body.Description = *ch.Description
	}
	if ch.Color != nil {
		body.Color = *ch.Color
	}
	if ch.ParentID != nil {
		body.ParentID = optional(*ch.ParentID)
	}

	var t Tag
	if err := c.do(ctx, http.MethodPut, "/api/v1/tags/"+url.PathEscape(id), nil, body, &t, true); err != nil {
		return nil, err
	}
	return &t, nil
}

func (c *Client) DeleteTag(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/tags/"+url.PathEscape(id), nil, nil, nil, true)
}

// optional maps an empty ID to nil; Homebox reads a missing parentId as "no parent".
func optional(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}
