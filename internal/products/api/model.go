package api

import (
	"strings"

	"github.com/xBlaz3kx/homebox-analytics/internal/products"
)

type searchQuery struct {
	Code   string `form:"code"`
	Vendor string `form:"vendor"`
	Text   string `form:"q"`
	// Sources may be repeated or comma separated.
	Sources []string `form:"source"`
	// Limit is a pointer so that an explicit 0 is rejected and a missing one isn't.
	Limit *int `form:"limit" binding:"omitempty,min=1"`
}

func (q searchQuery) query() products.Query {
	out := products.Query{Code: q.Code, Vendor: q.Vendor, Text: q.Text, Sources: splitList(q.Sources)}
	if q.Limit != nil {
		out.Limit = *q.Limit
	}
	return out
}

type syncQuery struct {
	// Sources may be repeated or comma separated.
	Sources []string `form:"source"`
}

// splitList flattens a query parameter that may be repeated, comma separated or both.
func splitList(values []string) []string {
	var out []string
	for _, v := range strings.Split(strings.Join(values, ","), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

type upsertProductsRequest struct {
	Products []products.Input `json:"products"`
}

type upsertProductsResponse struct {
	Saved int `json:"saved"`
}

// readyResponse holds "ok" or an error for each dependency.
type readyResponse map[string]string

type errorResponse struct {
	Error string `json:"error"`
}
