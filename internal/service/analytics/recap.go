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

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/homebox"
	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/observability"
)

const (
	defaultRecapLimit = 5
	maxRecapLimit     = 50
	monthLayout       = "2006-01"
	deletedItemName   = "Deleted item"
)

// StockEvent is a ledger event as far as the recap needs it.
type StockEvent struct {
	ItemID    string
	Type      string
	Delta     float64
	UnitPrice *float64
	Currency  string
	At        time.Time
}

func (e StockEvent) purchase() bool { return e.Type == "purchase" }

// used is the quantity consumed, including stock found missing in a stock-take, as in MetricConsumed.
func (e StockEvent) used() float64 {
	if e.Type == "consume" || (e.Type == "reconcile" && e.Delta < 0) {
		return -e.Delta
	}
	return 0
}

// span is a half-open time range.
type span struct{ from, to time.Time }

func (s span) contains(t time.Time) bool { return !t.Before(s.from) && t.Before(s.to) }

// Recap summarizes a calendar year: new items, consumption and spend, compared with the year before.
func (s *Service) Recap(ctx context.Context, q RecapQuery) (_ *Recap, err error) {
	ctx, sp := tracer.Start(ctx, "analytics.Recap")
	defer observability.End(sp, &err)

	now := s.now()
	loc, err := normalizeRecap(&q, now)
	if err != nil {
		return nil, err
	}
	sp.SetAttributes(attribute.Int("year", q.Year))

	year := span{time.Date(q.Year, 1, 1, 0, 0, 0, 0, loc), time.Date(q.Year+1, 1, 1, 0, 0, 0, 0, loc)}
	complete := !now.Before(year.to)
	if !complete {
		year.to = now.In(loc)
	}
	previous := span{year.from.AddDate(-1, 0, 0), year.to.AddDate(-1, 0, 0)}

	entities, err := s.homebox.ListAllEntitiesWithArchived(ctx)
	if err != nil {
		return nil, fmt.Errorf("list homebox items: %w", err)
	}
	tags, err := s.homebox.ListTags(ctx)
	if err != nil {
		return nil, fmt.Errorf("list homebox tags: %w", err)
	}
	tracked, err := s.repo.FirstEventAt(ctx)
	if err != nil {
		return nil, fmt.Errorf("find first event: %w", err)
	}
	// Later events are needed to work out how many of an item were added, see history.homeboxPaid.
	events, err := s.repo.Events(ctx, previous.from, now)
	if err != nil {
		return nil, fmt.Errorf("load events: %w", err)
	}
	for i := range events {
		events[i].Currency = s.currency(events[i].Currency)
	}

	h := newHistory(entities, tags, events, s.defaultCurrency)
	out := &Recap{Year: q.Year, From: year.from, To: year.to, Timezone: loc.String(), Complete: complete}
	if tracked != nil {
		t := tracked.In(loc)
		out.TrackedFrom = &t
		out.Compared = compared(year, previous, t)
	}
	out.NewItems = h.newItems(year, previous)
	out.Purchases = h.purchases(year)
	out.Consumption = h.consumption(year, out.Compared, q.Limit)
	out.Spend = h.spend(year, out.Compared, q.Limit)

	sp.SetAttributes(attribute.Int("items", len(entities)), attribute.Int("events", len(events)))
	return out, nil
}

// normalizeRecap validates the query, applies defaults and returns the timezone.
func normalizeRecap(q *RecapQuery, now time.Time) (*time.Location, error) {
	loc, err := time.LoadLocation(cmp.Or(q.Timezone, "UTC"))
	if err != nil {
		return nil, &ValidationError{fmt.Sprintf("unknown timezone %q", q.Timezone)}
	}

	now = now.In(loc)
	if q.Year == 0 {
		q.Year = now.Year()
		if now.Month() != time.December {
			q.Year--
		}
	}
	if q.Year < 1970 || q.Year > now.Year() {
		return nil, &ValidationError{fmt.Sprintf("year must be between 1970 and %d", now.Year())}
	}

	if q.Limit == 0 {
		q.Limit = defaultRecapLimit
	}
	if q.Limit < 0 || q.Limit > maxRecapLimit {
		return nil, &ValidationError{fmt.Sprintf("limit must be between 1 and %d", maxRecapLimit)}
	}
	return loc, nil
}

// compared returns the parts of both years to compare, or nil if the previous one wasn't tracked.
// A history that starts partway through the previous year must not look like growth, so both parts
// start on that day of the year.
func compared(year, previous span, tracked time.Time) *Compared {
	from := previous.from
	if start := truncate(tracked, IntervalDay); start.After(from) {
		from = start
	}
	if !from.Before(previous.to) {
		return nil
	}
	return &Compared{From: from.AddDate(1, 0, 0), To: year.to, PreviousFrom: from, PreviousTo: previous.to}
}

func (c *Compared) current() span  { return span{c.From, c.To} }
func (c *Compared) previous() span { return span{c.PreviousFrom, c.PreviousTo} }

// history is everything the recap is computed from.
type history struct {
	entities []homebox.EntitySummary
	items    map[string]Subject
	// categories of each item; none for deleted items.
	categories map[string][]Subject
	events     []StockEvent
	// currency of Homebox prices.
	currency string
}

func newHistory(entities []homebox.EntitySummary, tags []homebox.Tag, events []StockEvent, currency string) *history {
	h := &history{entities: entities, items: map[string]Subject{}, categories: map[string][]Subject{}, events: events, currency: currency}
	tagNames := map[string]string{}
	for _, t := range tags {
		tagNames[t.ID] = t.Name
	}
	for _, e := range entities {
		h.items[e.ID] = Subject{ID: e.ID, Name: e.Name}
		for _, t := range e.Tags {
			h.categories[e.ID] = append(h.categories[e.ID], Subject{ID: t.ID, Name: cmp.Or(tagNames[t.ID], t.Name)})
		}
	}
	return h
}

func (h *history) item(id string) Subject {
	if it, ok := h.items[id]; ok {
		return it
	}
	return Subject{ID: id, Name: deletedItemName, Deleted: true}
}

func (h *history) categoriesOf(itemID string) []Subject {
	if cs := h.categories[itemID]; len(cs) > 0 {
		return cs
	}
	return []Subject{{ID: UncategorizedKey, Name: "Uncategorized"}}
}

func (h *history) newItems(year, previous span) NewItems {
	out := NewItems{Categories: []CategoryCount{}}
	before := 0
	counts := map[Subject]int{}
	for _, e := range h.entities {
		if previous.contains(e.CreatedAt) {
			before++
		}
		if !year.contains(e.CreatedAt) {
			continue
		}
		out.Count++
		for _, c := range h.categoriesOf(e.ID) {
			counts[c]++
		}
	}
	for c, n := range counts {
		out.Categories = append(out.Categories, CategoryCount{Subject: c, Count: n})
	}
	slices.SortFunc(out.Categories, func(a, b CategoryCount) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), compareSubjects(a.Subject, b.Subject))
	})
	out.Trend = newTrend(float64(out.Count), float64(before))
	return out
}

func (h *history) purchases(year span) Purchased {
	var out Purchased
	for _, e := range h.events {
		if e.purchase() && year.contains(e.At) {
			out.Count++
			if e.UnitPrice == nil {
				out.Unpriced++
			}
		}
	}
	return out
}

// --- Consumption ---

// usage returns what was used in the period, most used first.
func (h *history) usage(period span) []Used {
	byItem := map[string]*Used{}
	for _, e := range h.events {
		q := e.used()
		if q <= 0 || !period.contains(e.At) {
			continue
		}
		u := byItem[e.ItemID]
		if u == nil {
			u = &Used{Subject: h.item(e.ItemID)}
			byItem[e.ItemID] = u
		}
		u.Quantity += q
		if e.Type == "consume" {
			u.Times++
		}
	}

	out := make([]Used, 0, len(byItem))
	for _, u := range byItem {
		u.Quantity = round(u.Quantity, 6)
		out = append(out, *u)
	}
	slices.SortFunc(out, func(a, b Used) int {
		return cmp.Or(cmp.Compare(b.Quantity, a.Quantity), cmp.Compare(b.Times, a.Times), compareSubjects(a.Subject, b.Subject))
	})
	return out
}

func (h *history) consumption(year span, c *Compared, limit int) Consumption {
	used := h.usage(year)
	out := Consumption{Items: len(used), ByCategory: []CategoryUsed{}}
	seen := map[string]bool{}
	for _, u := range used {
		out.Times += u.Times
		for _, cat := range h.categoriesOf(u.ID) {
			if !seen[cat.ID] {
				seen[cat.ID] = true
				out.ByCategory = append(out.ByCategory, CategoryUsed{Subject: cat, TopItem: u})
			}
		}
	}
	slices.SortFunc(out.ByCategory, func(a, b CategoryUsed) int { return compareSubjects(a.Subject, b.Subject) })
	out.Top = used[:min(limit, len(used))]

	if c != nil {
		values := func(us []Used) []ranked {
			rs := make([]ranked, len(us))
			for i, u := range us {
				rs[i] = ranked{u.Subject, u.Quantity}
			}
			return rs
		}
		t := newTrends(values(h.usage(c.current())), values(h.usage(c.previous())), limit, 6)
		for i := range out.Top {
			out.Top[i].Trend = t.of(out.Top[i].ID)
		}
		out.Movers = t.movers()
	}
	return out
}

// --- Spend ---

// payment is money spent on an item.
type payment struct {
	itemID   string
	currency string
	amount   float64
	at       time.Time
	homebox  bool
}

// payments are the priced purchases of the period, plus the Homebox price of items added in it
// that have no recorded purchase.
func (h *history) payments(period span) []payment {
	var out []payment
	bought := map[string]bool{}
	for _, e := range h.events {
		if !e.purchase() {
			continue
		}
		if e.At.Before(period.to) {
			bought[e.ItemID] = true
		}
		if e.UnitPrice != nil && *e.UnitPrice > 0 && period.contains(e.At) {
			out = append(out, payment{itemID: e.ItemID, currency: e.Currency, amount: e.Delta * *e.UnitPrice, at: e.At})
		}
	}

	for _, e := range h.entities {
		if e.PurchasePrice > 0 && !bought[e.ID] && period.contains(e.CreatedAt) {
			out = append(out, payment{itemID: e.ID, currency: h.currency, amount: h.homeboxPaid(e), at: e.CreatedAt, homebox: true})
		}
	}
	return out
}

// homeboxPaid multiplies the Homebox price by the quantity the item was added with. Homebox only
// has the current quantity, so what was used since is added back and later purchases are taken off.
func (h *history) homeboxPaid(e homebox.EntitySummary) float64 {
	quantity := e.Quantity
	for _, ev := range h.events {
		if ev.ItemID != e.ID {
			continue
		}
		quantity += ev.used()
		if ev.purchase() {
			quantity -= ev.Delta
		}
	}
	if quantity <= 0 {
		quantity = 1 // used up or given away without recording it, but it was bought
	}
	return quantity * e.PurchasePrice
}

func (a *Amount) add(p payment) {
	a.Total += p.amount
	if p.homebox {
		a.Homebox += p.amount
	} else {
		a.Logged += p.amount
	}
}

func (a Amount) rounded() Amount {
	return Amount{Total: round(a.Total, 2), Logged: round(a.Logged, 2), Homebox: round(a.Homebox, 2)}
}

// ledgerOf splits payments of one currency by item and by category, highest first.
func (h *history) ledgerOf(ps []payment) (total Amount, items, categories []SpendEntry) {
	byItem, byCategory := map[string]*SpendEntry{}, map[string]*SpendEntry{}
	add := func(m map[string]*SpendEntry, s Subject, p payment) {
		if m[s.ID] == nil {
			m[s.ID] = &SpendEntry{Subject: s}
		}
		m[s.ID].add(p)
	}
	for _, p := range ps {
		total.add(p)
		add(byItem, h.item(p.itemID), p)
		for _, c := range h.categoriesOf(p.itemID) {
			add(byCategory, c, p)
		}
	}

	sorted := func(m map[string]*SpendEntry) []SpendEntry {
		out := make([]SpendEntry, 0, len(m))
		for _, e := range m {
			e.SharePercent = round(e.Total/total.Total*100, 1)
			e.Amount = e.rounded()
			out = append(out, *e)
		}
		slices.SortFunc(out, func(a, b SpendEntry) int {
			return cmp.Or(cmp.Compare(b.Total, a.Total), compareSubjects(a.Subject, b.Subject))
		})
		return out
	}
	return total.rounded(), sorted(byItem), sorted(byCategory)
}

func (h *history) spend(year span, c *Compared, limit int) []Spend {
	split := func(period span) map[string][]payment {
		out := map[string][]payment{}
		for _, p := range h.payments(period) {
			out[p.currency] = append(out[p.currency], p)
		}
		return out
	}

	var current, previous map[string][]payment
	if c != nil {
		current, previous = split(c.current()), split(c.previous())
	}

	out := []Spend{}
	for currency, ps := range split(year) {
		total, items, categories := h.ledgerOf(ps)
		s := Spend{Currency: currency, Amount: total, ByCategory: []CategorySpend{}}

		seen := map[string]bool{}
		for _, it := range items {
			for _, cat := range h.categoriesOf(it.ID) {
				if !seen[cat.ID] {
					seen[cat.ID] = true
					s.ByCategory = append(s.ByCategory, CategorySpend{Subject: cat, TopItem: it})
				}
			}
		}
		slices.SortFunc(s.ByCategory, func(a, b CategorySpend) int { return compareSubjects(a.Subject, b.Subject) })
		s.TopItems = items[:min(limit, len(items))]
		s.TopCategories = categories[:min(limit, len(categories))]

		if c != nil {
			curTotal, curItems, curCategories := h.ledgerOf(current[currency])
			prevTotal, prevItems, prevCategories := h.ledgerOf(previous[currency])
			t := newTrend(curTotal.Total, prevTotal.Total)
			s.Trend = &t

			itemTrends := newTrends(spendRanks(curItems), spendRanks(prevItems), limit, 2)
			for i := range s.TopItems {
				s.TopItems[i].Trend = itemTrends.of(s.TopItems[i].ID)
			}
			categoryTrends := newTrends(spendRanks(curCategories), spendRanks(prevCategories), limit, 2)
			for i := range s.TopCategories {
				s.TopCategories[i].Trend = categoryTrends.of(s.TopCategories[i].ID)
			}
			s.CategoryMovers = categoryTrends.movers()
		}

		s.Months = months(year, c, ps, previous[currency])
		busiest := slices.MaxFunc(s.Months, func(a, b MonthSpend) int { return cmp.Compare(a.Total, b.Total) })
		s.BusiestMonth = busiest.Month
		out = append(out, s)
	}

	slices.SortFunc(out, func(a, b Spend) int {
		if (a.Currency == h.currency) != (b.Currency == h.currency) {
			if a.Currency == h.currency {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Currency, b.Currency)
	})
	return out
}

// months sums payments per month, up to the end of the year or now.
func months(year span, c *Compared, current, previous []payment) []MonthSpend {
	loc := year.from.Location()
	sum := func(ps []payment) map[string]float64 {
		out := map[string]float64{}
		for _, p := range ps {
			out[p.at.In(loc).Format(monthLayout)] += p.amount
		}
		return out
	}
	cur, prev := sum(current), sum(previous)

	var out []MonthSpend
	for m := year.from; m.Before(year.to); m = m.AddDate(0, 1, 0) {
		key := m.Format(monthLayout)
		ms := MonthSpend{Month: key, Total: round(cur[key], 2)}
		if last := m.AddDate(-1, 0, 0); c != nil && !last.Before(c.PreviousFrom) {
			v := round(prev[last.Format(monthLayout)], 2)
			ms.Previous = &v
		}
		out = append(out, ms)
	}
	return out
}

// --- Trends ---

// ranked is an entry of a list sorted from the highest value.
type ranked struct {
	Subject
	value float64
}

func spendRanks(es []SpendEntry) []ranked {
	out := make([]ranked, len(es))
	for i, e := range es {
		out[i] = ranked{e.Subject, e.Total}
	}
	return out
}

func newTrend(current, previous float64) Trend {
	t := Trend{Current: current, Previous: previous, Change: round(current-previous, 6)}
	if previous > 0 {
		pct := round((current/previous-1)*100, 1)
		t.ChangePercent = &pct
	}
	return t
}

type trends struct {
	subjects []Subject
	byID     map[string]*Trend
}

// newTrends compares two rankings. Entries are new if they weren't among the first limit before.
func newTrends(current, previous []ranked, limit, digits int) trends {
	t := trends{byID: map[string]*Trend{}}
	get := func(s Subject) *Trend {
		if t.byID[s.ID] == nil {
			t.byID[s.ID] = &Trend{}
			t.subjects = append(t.subjects, s)
		}
		return t.byID[s.ID]
	}
	for i, r := range current {
		tr := get(r.Subject)
		tr.Current, tr.Rank = r.value, i+1
	}
	for i, r := range previous {
		tr := get(r.Subject)
		tr.Previous, tr.PreviousRank = r.value, i+1
	}

	for _, tr := range t.byID {
		full := newTrend(tr.Current, tr.Previous)
		tr.Change, tr.ChangePercent = round(full.Change, digits), full.ChangePercent
		switch {
		case tr.Rank == 0:
			// Not in the compared part of this year, so there is no position to compare.
		case tr.PreviousRank == 0 || tr.PreviousRank > limit:
			tr.Movement = MovementNew
		case tr.Rank < tr.PreviousRank:
			tr.Movement = MovementUp
		case tr.Rank > tr.PreviousRank:
			tr.Movement = MovementDown
		default:
			tr.Movement = MovementSame
		}
	}
	return t
}

func (t trends) of(id string) *Trend {
	if tr := t.byID[id]; tr != nil {
		return tr
	}
	return &Trend{} // only seen outside the compared periods
}

// movers finds the biggest rise and fall. Ranks are left out: they belong to the top lists.
func (t trends) movers() *Movers {
	var out Movers
	for _, s := range t.subjects {
		tr := *t.byID[s.ID]
		tr.Rank, tr.PreviousRank, tr.Movement = 0, 0, ""
		if tr.Change > 0 && (out.Up == nil || tr.Change > out.Up.Trend.Change) {
			out.Up = &Mover{Subject: s, Trend: tr}
		}
		if tr.Change < 0 && (out.Down == nil || tr.Change < out.Down.Trend.Change) {
			out.Down = &Mover{Subject: s, Trend: tr}
		}
	}
	if out == (Movers{}) {
		return nil
	}
	return &out
}

// currency returns the requested currency, or the default one.
func (s *Service) currency(requested string) string {
	return cmp.Or(normalizeCurrency(requested), s.defaultCurrency)
}

func normalizeCurrency(c string) string { return strings.ToUpper(strings.TrimSpace(c)) }

func compareSubjects(a, b Subject) int {
	return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
}

func round(v float64, digits int) float64 {
	p := math.Pow10(digits)
	return math.Round(v*p) / p
}
