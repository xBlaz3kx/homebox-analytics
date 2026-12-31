package analytics

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/homebox"
)

func on(year int, m time.Month, d int) time.Time { return time.Date(year, m, d, 12, 0, 0, 0, time.UTC) }

func bought(item string, at time.Time, qty, price float64) StockEvent {
	return StockEvent{ItemID: item, Type: "purchase", Delta: qty, UnitPrice: &price, At: at}
}

func consumed(item string, at time.Time, qty float64) StockEvent {
	return StockEvent{ItemID: item, Type: "consume", Delta: -qty, At: at}
}

var recapTags = []homebox.Tag{{ID: "food", Name: "Food"}, {ID: "drinks", Name: "Drinks"}, {ID: "tools", Name: "Tools"}}

func recapItem(id, name string, created time.Time, tags ...string) homebox.EntitySummary {
	e := homebox.EntitySummary{ID: id, Name: name, Quantity: 1, CreatedAt: created}
	for _, t := range tags {
		e.Tags = append(e.Tags, homebox.Tag{ID: t})
	}
	return e
}

func recapOf(t *testing.T, now time.Time, hb *fakeHomebox, q RecapQuery, events ...StockEvent) *Recap {
	t.Helper()
	hb.tags = recapTags
	svc := NewService(&fakeRepo{events: events}, hb, "EUR")
	svc.now = func() time.Time { return now }
	r, err := svc.Recap(context.Background(), q)
	require.NoError(t, err)
	return r
}

func pantry(created time.Time) *fakeHomebox {
	return &fakeHomebox{entities: []homebox.EntitySummary{
		recapItem("coffee", "Coffee", created, "food", "drinks"),
		recapItem("rice", "Rice", created, "food"),
		recapItem("tape", "Tape", created),
	}}
}

func ids[T any](xs []T, id func(T) string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = id(x)
	}
	return out
}

func spendID(e SpendEntry) string { return e.ID }

func TestRecapYear(t *testing.T) {
	year := func(now time.Time, q RecapQuery) (*Recap, error) {
		svc := NewService(&fakeRepo{}, &fakeHomebox{}, "EUR")
		svc.now = func() time.Time { return now }
		return svc.Recap(context.Background(), q)
	}

	r, err := year(on(2026, 12, 29), RecapQuery{})
	require.NoError(t, err)
	assert.Equal(t, 2026, r.Year, "December recaps the current year")
	assert.False(t, r.Complete)
	assert.Equal(t, on(2026, 12, 29), r.To)

	r, err = year(on(2027, 1, 2), RecapQuery{})
	require.NoError(t, err)
	assert.Equal(t, 2026, r.Year)
	assert.True(t, r.Complete)

	// Already 2027 in Ljubljana.
	r, err = year(time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC), RecapQuery{Year: 2027, Timezone: "Europe/Ljubljana"})
	require.NoError(t, err)
	assert.Equal(t, 2027, r.Year)

	for _, q := range []RecapQuery{{Year: 2028}, {Year: 12}, {Timezone: "Mars"}, {Limit: 51}} {
		_, err := year(on(2027, 1, 2), q)
		assert.ErrorAs(t, err, new(*ValidationError), "%+v", q)
	}
}

func TestRecapEmptyYear(t *testing.T) {
	r := recapOf(t, on(2027, 1, 2), &fakeHomebox{}, RecapQuery{})
	assert.Nil(t, r.TrackedFrom)
	assert.Nil(t, r.Compared)

	b, err := json.Marshal(r)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"spend":[]`)
	assert.Contains(t, string(b), `"top":[]`)
	assert.Contains(t, string(b), `"categories":[]`)
}

func TestRecapYearBoundariesFollowTimezone(t *testing.T) {
	newYear := time.Date(2025, 12, 31, 23, 30, 0, 0, time.UTC) // 00:30 on January 1 in Ljubljana
	hb := &fakeHomebox{entities: []homebox.EntitySummary{recapItem("rice", "Rice", newYear, "food")}}

	r := recapOf(t, on(2026, 12, 29), hb, RecapQuery{Timezone: "Europe/Ljubljana"}, consumed("rice", newYear, 2))
	assert.Equal(t, 1, r.NewItems.Count)
	assert.Equal(t, 1, r.Consumption.Items)

	r = recapOf(t, on(2026, 12, 29), hb, RecapQuery{}, consumed("rice", newYear, 2))
	assert.Zero(t, r.NewItems.Count)
	assert.Zero(t, r.Consumption.Items)
}

func TestRecapNewItems(t *testing.T) {
	hb := pantry(on(2026, 3, 1))
	hb.archived = []homebox.EntitySummary{recapItem("saw", "Saw", on(2026, 4, 1), "tools"), recapItem("lamp", "Lamp", on(2025, 4, 1))}
	r := recapOf(t, on(2026, 12, 29), hb, RecapQuery{})

	assert.Equal(t, 4, r.NewItems.Count, "archived items count")
	assert.Equal(t, 1.0, r.NewItems.Trend.Previous, "known without any event history")
	assert.Equal(t, 300.0, *r.NewItems.Trend.ChangePercent)
	assert.Equal(t, []CategoryCount{
		{Subject{ID: "food", Name: "Food"}, 2},
		{Subject{ID: "drinks", Name: "Drinks"}, 1},
		{Subject{ID: "tools", Name: "Tools"}, 1},
		{Subject{ID: UncategorizedKey, Name: "Uncategorized"}, 1},
	}, r.NewItems.Categories)
}

func TestRecapConsumption(t *testing.T) {
	r := recapOf(t, on(2026, 12, 29), pantry(on(2020, 1, 1)), RecapQuery{Limit: 3},
		consumed("coffee", on(2026, 5, 1), 2), consumed("coffee", on(2026, 6, 1), 1),
		StockEvent{ItemID: "coffee", Type: "reconcile", Delta: -1, At: on(2026, 7, 1)},
		StockEvent{ItemID: "coffee", Type: "reconcile", Delta: 5, At: on(2026, 7, 2)},
		StockEvent{ItemID: "rice", Type: "adjust", Delta: -9, At: on(2026, 7, 2)},
		consumed("rice", on(2026, 5, 1), 3),
		consumed("tape", on(2026, 5, 1), 3),
		consumed("gone", on(2026, 5, 1), 1),
	)

	c := r.Consumption
	assert.Equal(t, 4, c.Items)
	assert.Equal(t, 5, c.Times)
	assert.Equal(t, []Used{
		{Subject: Subject{ID: "coffee", Name: "Coffee"}, Quantity: 4, Times: 2},
		{Subject: Subject{ID: "rice", Name: "Rice"}, Quantity: 3, Times: 1},
		{Subject: Subject{ID: "tape", Name: "Tape"}, Quantity: 3, Times: 1},
	}, c.Top, "ties are sorted by name")
	assert.Equal(t, []string{"Drinks:coffee", "Food:coffee", "Uncategorized:tape"},
		ids(c.ByCategory, func(c CategoryUsed) string { return c.Name + ":" + c.TopItem.ID }))

	r = recapOf(t, on(2026, 12, 29), pantry(on(2020, 1, 1)), RecapQuery{}, consumed("gone", on(2026, 5, 1), 1))
	assert.Equal(t, Subject{ID: "gone", Name: deletedItemName, Deleted: true}, r.Consumption.Top[0].Subject)
}

func TestRecapSpend(t *testing.T) {
	usd := bought("rice", on(2026, 3, 1), 1, 50)
	usd.Currency = "USD"
	hb := pantry(on(2020, 1, 1))
	tv := recapItem("tv", "TV", on(2026, 11, 20), "tools")
	tv.PurchasePrice = 60
	rice := &hb.entities[1]
	rice.PurchasePrice, rice.CreatedAt = 999, on(2026, 1, 1)
	hb.entities = append(hb.entities, tv)

	r := recapOf(t, on(2026, 12, 29), hb, RecapQuery{},
		bought("coffee", on(2026, 2, 1), 3, 10), bought("rice", on(2026, 2, 5), 5, 2), usd,
		StockEvent{ItemID: "tape", Type: "purchase", Delta: 1, At: on(2026, 2, 1)},
	)

	assert.Equal(t, Purchased{Count: 4, Unpriced: 1}, r.Purchases)
	require.Len(t, r.Spend, 2)
	eur := r.Spend[0]
	assert.Equal(t, "EUR", eur.Currency, "the default currency comes first")
	assert.Equal(t, Amount{Total: 100, Logged: 40, Homebox: 60}, eur.Amount, "a Homebox price is ignored once there is a purchase")
	assert.Equal(t, []string{"tv", "coffee", "rice"}, ids(eur.TopItems, spendID))
	assert.Equal(t, 60.0, eur.TopItems[0].SharePercent)
	assert.Equal(t, []string{"tools", "food", "drinks"}, ids(eur.TopCategories, spendID))
	assert.Equal(t, 40.0, eur.TopCategories[1].Total, "coffee counts in both of its categories")
	assert.Equal(t, 30.0, eur.TopCategories[2].Total)
	assert.Equal(t, []string{"Drinks:coffee", "Food:coffee", "Tools:tv"},
		ids(eur.ByCategory, func(c CategorySpend) string { return c.Name + ":" + c.TopItem.ID }))
	assert.Equal(t, "2026-11", eur.BusiestMonth)
	require.Len(t, eur.Months, 12)
	assert.Equal(t, MonthSpend{Month: "2026-02", Total: 40}, eur.Months[1])
	assert.Equal(t, 50.0, r.Spend[1].Total)
}

func TestRecapHomeboxPriceUsesAddedQuantity(t *testing.T) {
	added := on(2026, 2, 1)
	for name, tc := range map[string]struct {
		quantity float64
		events   []StockEvent
		want     float64
	}{
		"unchanged":            {quantity: 3, want: 30},
		"partly used":          {quantity: 1, events: []StockEvent{consumed("x", on(2026, 5, 1), 2)}, want: 30},
		"gone without a trace": {quantity: 0, want: 10},
		"bought again later":   {quantity: 5, events: []StockEvent{bought("x", on(2027, 2, 1), 4, 11)}, want: 10},
	} {
		t.Run(name, func(t *testing.T) {
			x := recapItem("x", "X", added)
			x.PurchasePrice, x.Quantity = 10, tc.quantity
			r := recapOf(t, on(2027, 3, 1), &fakeHomebox{entities: []homebox.EntitySummary{x}}, RecapQuery{Year: 2026}, tc.events...)
			require.Len(t, r.Spend, 1)
			assert.Equal(t, tc.want, r.Spend[0].Total)
		})
	}
}

func TestRecapTrends(t *testing.T) {
	r := recapOf(t, on(2027, 1, 5), pantry(on(2020, 1, 1)), RecapQuery{Limit: 2},
		consumed("rice", on(2024, 6, 1), 1),
		bought("rice", on(2025, 2, 1), 1, 40), bought("coffee", on(2025, 3, 1), 1, 20), bought("tape", on(2025, 3, 1), 1, 5),
		bought("coffee", on(2026, 2, 1), 1, 50), bought("tape", on(2026, 3, 1), 1, 30), bought("rice", on(2026, 3, 1), 1, 10),
		consumed("coffee", on(2025, 3, 1), 4), consumed("rice", on(2025, 3, 1), 1),
		consumed("coffee", on(2026, 3, 1), 1), consumed("rice", on(2026, 3, 1), 6),
	)

	require.NotNil(t, r.Compared)
	assert.Equal(t, r.From, r.Compared.From, "both years were fully tracked")

	s := r.Spend[0]
	assert.Equal(t, 65.0, s.Trend.Previous)
	assert.Equal(t, 38.5, *s.Trend.ChangePercent)
	coffee, tape := s.TopItems[0].Trend, s.TopItems[1].Trend
	assert.Equal(t, MovementUp, coffee.Movement)
	assert.Equal(t, 2, coffee.PreviousRank)
	assert.Equal(t, MovementNew, tape.Movement, "third last year, so not in the top 2")
	assert.Equal(t, 3, tape.PreviousRank)
	assert.Equal(t, "drinks", s.CategoryMovers.Up.ID)
	assert.Nil(t, s.CategoryMovers.Down, "Food spend stayed at 60")
	assert.Equal(t, 40.0, *s.Months[1].Previous)

	c := r.Consumption
	assert.Equal(t, "rice", c.Movers.Up.ID)
	assert.Equal(t, 500.0, *c.Movers.Up.Trend.ChangePercent)
	assert.Equal(t, "coffee", c.Movers.Down.ID)
	assert.Equal(t, MovementDown, c.Top[1].Trend.Movement)
}

func TestRecapComparesOnlyTrackedPeriod(t *testing.T) {
	events := []StockEvent{
		bought("coffee", on(2026, 11, 10), 1, 10),
		bought("coffee", on(2027, 3, 1), 1, 500), bought("coffee", on(2027, 11, 20), 1, 15),
	}
	r := recapOf(t, on(2028, 1, 5), pantry(on(2020, 1, 1)), RecapQuery{}, events...)

	require.NotNil(t, r.Compared)
	assert.Equal(t, time.Date(2027, 11, 10, 0, 0, 0, 0, time.UTC), r.Compared.From)
	assert.Equal(t, time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC), r.Compared.PreviousFrom)
	s := r.Spend[0]
	assert.Equal(t, 515.0, s.Total, "the total covers the whole year")
	assert.Equal(t, 15.0, s.Trend.Current)
	assert.Equal(t, 50.0, *s.Trend.ChangePercent)
	assert.Nil(t, s.Months[10].Previous, "November 2026 was only partly tracked")
	assert.Zero(t, *s.Months[11].Previous)

	r = recapOf(t, on(2026, 12, 29), pantry(on(2020, 1, 1)), RecapQuery{}, events...)
	assert.Nil(t, r.Compared, "nothing was tracked in 2025")
	assert.Nil(t, r.Spend[0].Trend)
	assert.Nil(t, r.Spend[0].Months[11].Previous)
}

func TestRecapUnfinishedYearComparesSameDates(t *testing.T) {
	r := recapOf(t, on(2027, 6, 15), pantry(on(2020, 1, 1)), RecapQuery{Year: 2027},
		consumed("rice", on(2025, 1, 1), 1),
		bought("rice", on(2026, 6, 1), 1, 10), bought("rice", on(2026, 6, 20), 1, 99), bought("rice", on(2027, 6, 1), 1, 20))
	s := r.Spend[0]
	assert.Equal(t, 10.0, s.Trend.Previous)
	require.Len(t, s.Months, 6, "months that haven't started are left out")
	assert.Equal(t, 10.0, *s.Months[5].Previous)
}
