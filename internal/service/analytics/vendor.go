package analytics

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/observability"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/vendor"
)

const defaultVendorPricesLimit = 20

// VendorPricesQuery selects the items to compare; without items and categories it covers all of them.
type VendorPricesQuery struct {
	Items      []string
	Categories []string
	Currency   string
	From       time.Time
	To         time.Time
	Limit      int
}

// VendorPrice is what an item costs at one vendor, per the unit of the item.
type VendorPrice struct {
	Vendor string `json:"vendor"`
	// Average is the total paid divided by the total amount bought.
	Average float64 `json:"average"`
	// AbovePercent is how much Average is above that of the item's cheapest vendor.
	AbovePercent float64   `json:"above_cheapest_percent"`
	Latest       PricePaid `json:"latest"`
	Purchases    int       `json:"purchases"`
}

type ItemVendorPrices struct {
	ItemID string `json:"item_id"`
	Name   string `json:"name"`
	// Unit is what the prices are per: "kg", "l", or "unit" as counted in Homebox.
	Unit string `json:"unit"`
	// Vendors are sorted by average price, cheapest first.
	Vendors []VendorPrice `json:"vendors"`
}

type VendorPrices struct {
	From     time.Time          `json:"from"`
	To       time.Time          `json:"to"`
	Currency string             `json:"currency"`
	Items    []ItemVendorPrices `json:"items"`
	Skipped  *Skipped           `json:"skipped,omitempty"`
}

// VendorPrices compares what items cost at each vendor, biggest difference first. Items bought at a
// single vendor come last.
func (s *Service) VendorPrices(ctx context.Context, q VendorPricesQuery) (_ *VendorPrices, err error) {
	ctx, span := tracer.Start(ctx, "analytics.VendorPrices")
	defer observability.End(span, &err)

	if q.Limit <= 0 {
		q.Limit = defaultVendorPricesLimit
	}
	if err := s.normalizeRange(&q.From, &q.To); err != nil {
		return nil, err
	}

	items, err := s.scope(ctx, Query{Items: q.Items, Categories: q.Categories, GroupBy: GroupByItem})
	if err != nil {
		return nil, err
	}
	purchases, err := s.purchases(ctx, itemIDs(items), q.To)
	if err != nil {
		return nil, err
	}

	// Each vendor is shown the way it was spelled last.
	names := map[string]string{}
	for _, p := range purchases {
		names[vendor.Key(p.Vendor)] = strings.TrimSpace(p.Vendor)
	}

	out := &VendorPrices{From: q.From, To: q.To, Currency: s.currency(q.Currency), Items: []ItemVendorPrices{}}
	prices, skipped := comparable(purchases, out.Currency, q.From)
	noVendor := 0
	for _, it := range items {
		ip := prices[it.id]
		vendors, unknown := ip.byVendor(q.From, names)
		noVendor += unknown
		if len(vendors) > 0 {
			out.Items = append(out.Items, ItemVendorPrices{ItemID: it.id, Name: it.name, Unit: ip.unit, Vendors: vendors})
		}
	}
	if noVendor > 0 {
		if skipped == nil {
			skipped = &Skipped{}
		}
		skipped.NoVendor = noVendor
	}
	out.Skipped = skipped
	skipped.trace(span)
	span.SetAttributes(attribute.Int("purchases.skipped.no_vendor", noVendor))

	spread := func(i ItemVendorPrices) float64 {
		if len(i.Vendors) == 1 {
			return -1
		}
		return i.Vendors[len(i.Vendors)-1].AbovePercent
	}
	slices.SortStableFunc(out.Items, func(a, b ItemVendorPrices) int {
		return cmp.Or(cmp.Compare(spread(b), spread(a)), cmp.Compare(a.Name, b.Name))
	})
	out.Items = out.Items[:min(len(out.Items), q.Limit)]
	span.SetAttributes(attribute.Int("items.resolved", len(items)), attribute.Int("items.compared", len(out.Items)))
	return out, nil
}

// byVendor averages the purchases since from per vendor, cheapest first, and counts those without one.
func (ip itemPrices) byVendor(from time.Time, names map[string]string) (_ []VendorPrice, unknown int) {
	groups := map[string][]Purchase{}
	for _, p := range ip.purchases {
		if p.At.Before(from) {
			continue
		}
		key := vendor.Key(p.Vendor)
		if key == "" {
			unknown++
			continue
		}
		groups[key] = append(groups[key], p)
	}

	out := make([]VendorPrice, 0, len(groups))
	for key, ps := range groups {
		last := ps[len(ps)-1]
		out = append(out, VendorPrice{
			Vendor: names[key], Average: ip.average(ps), Purchases: len(ps),
			Latest: PricePaid{Price: last.paid() / last.amount(ip.unit), At: last.At},
		})
	}
	slices.SortFunc(out, func(a, b VendorPrice) int {
		return cmp.Or(cmp.Compare(a.Average, b.Average), cmp.Compare(a.Vendor, b.Vendor))
	})
	for i := range out {
		out[i].AbovePercent = math.Round((out[i].Average/out[0].Average-1)*1e4) / 1e2
	}
	return out, unknown
}
