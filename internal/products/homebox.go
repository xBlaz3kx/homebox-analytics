package products

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/homebox"
)

// Homebox is the subset of the Homebox client the source needs.
type Homebox interface {
	ListAllEntities(ctx context.Context, tagIDs []string) ([]homebox.EntitySummary, error)
	GetEntity(ctx context.Context, id string) (*homebox.Entity, error)
}

// HomeboxSource supplies the items of a Homebox. Archived items are left out.
type HomeboxSource struct {
	client     Homebox
	codeFields []string
}

func NewHomeboxSource(client Homebox, codeFields []string) *HomeboxSource {
	return &HomeboxSource{client: client, codeFields: codeFields}
}

func (h *HomeboxSource) Name() string { return SourceHomebox }

func (h *HomeboxSource) List(ctx context.Context) ([]RecordRef, error) {
	items, err := h.client.ListAllEntities(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("list homebox items: %w", err)
	}

	refs := make([]RecordRef, 0, len(items))
	for _, item := range items {
		if item.Archived {
			continue
		}
		// The code fields are part of the version, so changing that setting reads every item again.
		version := item.UpdatedAt.UTC().Format(time.RFC3339Nano) + "|" + strings.Join(h.codeFields, ",")
		refs = append(refs, RecordRef{ExternalID: item.ID, Version: version})
	}
	return refs, nil
}

// Get reads the items one by one, because Homebox only returns custom fields for a single item.
func (h *HomeboxSource) Get(ctx context.Context, refs []RecordRef) ([]Record, error) {
	records := make([]Record, 0, len(refs))
	for _, ref := range refs {
		entity, err := h.client.GetEntity(ctx, ref.ExternalID)
		switch {
		case errors.Is(err, homebox.ErrNotFound):
			// Deleted since it was listed. The next sync removes the stored record.
			continue
		case err != nil:
			return nil, fmt.Errorf("get homebox item %s: %w", ref.ExternalID, err)
		}
		r, err := h.input(entity).record(SourceHomebox)
		if err != nil {
			return nil, fmt.Errorf("homebox item %s: %w", ref.ExternalID, err)
		}
		r.Version = ref.Version
		records = append(records, r)
	}
	return records, nil
}

// input leaves out the serial number and asset ID, which identify one specimen and not the product.
func (h *HomeboxSource) input(e *homebox.Entity) Input {
	in := Input{ExternalID: e.ID, Name: e.Name, Brand: e.Manufacturer, Description: e.Description}
	if e.ModelNumber != "" {
		in.Description = strings.TrimSpace("Model: " + e.ModelNumber + "\n" + e.Description)
	}
	for _, t := range e.Tags {
		in.Categories = append(in.Categories, t.Name)
	}
	for _, f := range e.Fields {
		if !slices.ContainsFunc(h.codeFields, func(name string) bool { return strings.EqualFold(name, f.Name) }) {
			continue
		}
		// A field may hold several codes separated by commas or semicolons.
		for _, v := range strings.FieldsFunc(f.TextValue, func(r rune) bool { return r == ',' || r == ';' }) {
			in.Codes = append(in.Codes, CodeInput{Value: v, Vendor: e.PurchaseFrom})
		}
	}
	return in
}
