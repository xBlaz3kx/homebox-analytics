package analytics

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/observability"
)

// UnitItem is the price unit of items compared per unit as counted in Homebox. Items bought with a
// weight or volume are compared per "kg" or "l" instead.
const UnitItem = "unit"

const defaultChangesLimit = 20

// Purchase is a purchase event as far as its price is concerned.
type Purchase struct {
	ItemID    string
	Quantity  float64
	UnitPrice *float64
	// Measure is the total weight (kg) or volume (l), if known.
	Measure     *float64
	MeasureUnit string
	Currency    string
	Vendor      string
	At          time.Time
}

func (p Purchase) priced() bool { return p.UnitPrice != nil && *p.UnitPrice > 0 }

func (p Purchase) paid() float64 { return p.Quantity * *p.UnitPrice }

// amount is what the price is divided by: the measure for items compared per kg or litre.
func (p Purchase) amount(unit string) float64 {
	if unit == UnitItem {
		return p.Quantity
	}
	return *p.Measure
}

// Skipped counts purchases in the requested range that a price result leaves out.
type Skipped struct {
	// NoPrice purchases were recorded without a price, or for free.
	NoPrice int `json:"no_price"`
	// OtherCurrency purchases were paid in another currency; nothing is converted.
	OtherCurrency int `json:"other_currency"`
	// OtherUnit purchases can't be compared with the rest of the item's purchases, e.g. no weight
	// was recorded for an item otherwise bought by weight.
	OtherUnit int `json:"other_unit"`
	// NoVendor purchases were recorded without a vendor; only set when comparing vendors.
	NoVendor int `json:"no_vendor,omitempty"`
}

// trace records why purchases are missing from a result.
func (s *Skipped) trace(span trace.Span) {
	if s == nil {
		return
	}
	span.SetAttributes(
		attribute.Int("purchases.skipped.no_price", s.NoPrice),
		attribute.Int("purchases.skipped.other_currency", s.OtherCurrency),
		attribute.Int("purchases.skipped.other_unit", s.OtherUnit),
	)
}

// itemPrices are the comparable purchases of one item, oldest first.
type itemPrices struct {
	unit      string
	purchases []Purchase
}

// average is the total paid divided by the total amount bought.
func (ip itemPrices) average(ps []Purchase) float64 {
	var paid, amount float64
	for _, p := range ps {
		paid += p.paid()
		amount += p.amount(ip.unit)
	}
	return paid / amount
}

// comparable groups purchases (oldest first) by item, keeping those that can be compared with each
// other: same currency and same unit. An item is compared per kg or litre as soon as one of its
// purchases has a measure; the latest one decides which. Skipped only counts purchases since from.
func comparable(purchases []Purchase, currency string, from time.Time) (map[string]itemPrices, *Skipped) {
	var skipped Skipped
	skip := func(n *int, p Purchase) {
		if !p.At.Before(from) {
			*n++
		}
	}

	units := map[string]string{}
	var candidates []Purchase
	for _, p := range purchases {
		switch {
		case !p.priced():
			skip(&skipped.NoPrice, p)
		case p.Currency != currency:
			skip(&skipped.OtherCurrency, p)
		default:
			candidates = append(candidates, p)
			if p.Measure != nil {
				units[p.ItemID] = p.MeasureUnit
			}
		}
	}

	out := map[string]itemPrices{}
	for _, p := range candidates {
		unit := cmp.Or(units[p.ItemID], UnitItem)
		if unit != UnitItem && p.MeasureUnit != unit {
			skip(&skipped.OtherUnit, p)
			continue
		}
		ip := out[p.ItemID]
		ip.unit = unit
		ip.purchases = append(ip.purchases, p)
		out[p.ItemID] = ip
	}

	if skipped == (Skipped{}) {
		return out, nil
	}
	return out, &skipped
}

// priceRow is an item's price per bucket.
type priceRow struct {
	// prices are 0 until the first known price, then repeated across empty buckets.
	prices []float64
	// spend is the total paid within the buckets.
	spend float64
}

func (ip itemPrices) row(starts []time.Time, interval Interval) priceRow {
	row := priceRow{prices: make([]float64, len(starts))}
	loc := starts[0].Location()

	byBucket := map[string][]Purchase{}
	var last string // the latest bucket before the range, whose price is the starting point
	for _, p := range ip.purchases {
		b := truncate(p.At.In(loc), interval)
		k := b.Format(bucketLayout)
		byBucket[k] = append(byBucket[k], p)
		if b.Before(starts[0]) {
			last = k
		}
	}

	price := 0.0
	if last != "" {
		price = ip.average(byBucket[last])
	}
	for i, b := range starts {
		if ps := byBucket[b.Format(bucketLayout)]; len(ps) > 0 {
			price = ip.average(ps)
			for _, p := range ps {
				row.spend += p.paid()
			}
		}
		row.prices[i] = price
	}
	return row
}

// points skips the buckets before the first known price.
func (r priceRow) points(starts []time.Time) []Point {
	pts := []Point{}
	for i, b := range starts {
		if r.prices[i] > 0 {
			pts = append(pts, Point{T: b, V: r.prices[i]})
		}
	}
	return pts
}

// indexPoints combines rows into a price index starting at 100. Each bucket multiplies the index by
// the geometric mean of the items' price changes, weighted by their spend in the range. An item
// joins once it has two prices, so a new item doesn't move the index, and a temporary discount
// returns the index to where it was.
func indexPoints(starts []time.Time, rows []priceRow) []Point {
	pts := []Point{}
	index := 100.0
	for i, b := range starts {
		var known bool
		var change, weight float64
		for _, r := range rows {
			// Items not bought in the range have no weight and no price movement.
			if r.spend == 0 || r.prices[i] == 0 {
				continue
			}
			known = true
			if i > 0 && r.prices[i-1] > 0 {
				change += r.spend * math.Log(r.prices[i]/r.prices[i-1])
				weight += r.spend
			}
		}
		if weight > 0 {
			index *= math.Exp(change / weight)
		}
		if known {
			pts = append(pts, Point{T: b, V: index})
		}
	}
	return pts
}

// priceSeries builds the series of the price metrics.
func priceSeries(starts []time.Time, items []scopeItem, prices map[string]itemPrices, q Query) []Series {
	type member struct {
		group
		rows []priceRow
	}
	kind := map[GroupBy]SeriesKind{GroupByItem: KindItem, GroupByCategory: KindCategory, GroupByTotal: KindTotal}[q.GroupBy]

	series := []Series{}
	members := map[string]*member{}
	for _, it := range items {
		ip, known := prices[it.id]
		var row priceRow
		if known {
			row = ip.row(starts, q.Interval)
		}

		if q.Metric == MetricPrice {
			s := Series{Key: it.id, Kind: kind, Name: it.name, Points: []Point{}}
			if known {
				s.Unit = ip.unit
				s.Points = row.points(starts)
			}
			series = append(series, s)
			continue
		}

		groups := it.groups
		if q.GroupBy == GroupByItem {
			groups = []group{{key: it.id, name: it.name}}
		}
		for _, g := range groups {
			if members[g.key] == nil {
				members[g.key] = &member{group: g}
			}
			if known {
				members[g.key].rows = append(members[g.key].rows, row)
			}
		}
	}
	for _, m := range members {
		series = append(series, Series{Key: m.key, Kind: kind, Name: m.name, Points: indexPoints(starts, m.rows)})
	}

	sortSeries(series)
	return series
}

// currency returns the requested currency, or the default one.
func (s *Service) currency(requested string) string {
	return cmp.Or(normalizeCurrency(requested), s.defaultCurrency)
}

func normalizeCurrency(c string) string { return strings.ToUpper(strings.TrimSpace(c)) }

// purchases loads the items' purchases before to, oldest first. Those saved without a currency are
// taken to be in the default one.
func (s *Service) purchases(ctx context.Context, ids []string, to time.Time) ([]Purchase, error) {
	ps, err := s.repo.Purchases(ctx, ids, to)
	if err != nil {
		return nil, fmt.Errorf("load purchases: %w", err)
	}
	for i := range ps {
		ps[i].Currency = s.currency(ps[i].Currency)
	}
	return ps, nil
}

type Direction string

const (
	DirectionUp   Direction = "up"
	DirectionDown Direction = "down"
)

// ChangesQuery selects the items to compare; without items and categories it covers all of them.
type ChangesQuery struct {
	Items      []string
	Categories []string
	// Direction keeps only items that got more expensive (up) or cheaper (down).
	Direction Direction
	Currency  string
	From      time.Time
	To        time.Time
	Limit     int
}

// PricePaid is the price of a single purchase, per the unit of the item.
type PricePaid struct {
	Price  float64   `json:"price"`
	At     time.Time `json:"at"`
	Vendor string    `json:"vendor,omitempty"`
}

type PriceChange struct {
	ItemID string `json:"item_id"`
	Name   string `json:"name"`
	// Unit is what the prices are per: "kg", "l", or "unit" as counted in Homebox.
	Unit string `json:"unit"`
	// First is the last purchase before the range, or else the first one in it.
	First   PricePaid `json:"first"`
	Latest  PricePaid `json:"latest"`
	Lowest  PricePaid `json:"lowest"`
	Highest PricePaid `json:"highest"`
	// Purchases is the number of purchases compared, including First.
	Purchases     int     `json:"purchases"`
	ChangePercent float64 `json:"change_percent"`
}

type PriceChanges struct {
	From     time.Time     `json:"from"`
	To       time.Time     `json:"to"`
	Currency string        `json:"currency"`
	Items    []PriceChange `json:"items"`
	Skipped  *Skipped      `json:"skipped,omitempty"`
}

// PriceChanges lists how item prices moved in a range, biggest change first. Items need a purchase
// in the range and an earlier one to compare it with.
func (s *Service) PriceChanges(ctx context.Context, q ChangesQuery) (_ *PriceChanges, err error) {
	ctx, span := tracer.Start(ctx, "analytics.PriceChanges")
	defer observability.End(span, &err)

	if q.Direction != "" && q.Direction != DirectionUp && q.Direction != DirectionDown {
		return nil, &ValidationError{"direction must be one of up, down"}
	}
	if q.Limit <= 0 {
		q.Limit = defaultChangesLimit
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

	out := &PriceChanges{From: q.From, To: q.To, Currency: s.currency(q.Currency), Items: []PriceChange{}}
	prices, skipped := comparable(purchases, out.Currency, q.From)
	out.Skipped = skipped
	skipped.trace(span)
	for _, it := range items {
		c, ok := prices[it.id].change(q.From)
		if !ok || (q.Direction == DirectionUp && c.ChangePercent <= 0) || (q.Direction == DirectionDown && c.ChangePercent >= 0) {
			continue
		}
		c.ItemID, c.Name = it.id, it.name
		out.Items = append(out.Items, c)
	}

	slices.SortStableFunc(out.Items, func(a, b PriceChange) int {
		return cmp.Or(cmp.Compare(math.Abs(b.ChangePercent), math.Abs(a.ChangePercent)), cmp.Compare(a.Name, b.Name))
	})
	out.Items = out.Items[:min(len(out.Items), q.Limit)]
	span.SetAttributes(attribute.Int("items.resolved", len(items)), attribute.Int("items.changed", len(out.Items)))
	return out, nil
}

// change compares the purchases since from with the last one before it.
func (ip itemPrices) change(from time.Time) (PriceChange, bool) {
	start := slices.IndexFunc(ip.purchases, func(p Purchase) bool { return !p.At.Before(from) })
	if start < 0 {
		return PriceChange{}, false
	}
	ps := ip.purchases[max(start-1, 0):]
	if len(ps) < 2 {
		return PriceChange{}, false
	}

	paid := make([]PricePaid, len(ps))
	for i, p := range ps {
		paid[i] = PricePaid{Price: p.paid() / p.amount(ip.unit), At: p.At, Vendor: p.Vendor}
	}
	byPrice := func(a, b PricePaid) int { return cmp.Compare(a.Price, b.Price) }
	first, latest := paid[0], paid[len(paid)-1]
	return PriceChange{
		Unit: ip.unit, First: first, Latest: latest,
		Lowest: slices.MinFunc(paid, byPrice), Highest: slices.MaxFunc(paid, byPrice),
		Purchases:     len(paid),
		ChangePercent: math.Round((latest.Price/first.Price-1)*1e4) / 1e2,
	}, true
}
