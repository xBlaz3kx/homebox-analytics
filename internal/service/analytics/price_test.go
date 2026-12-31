package analytics

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xBlaz3kx/homebox-analytics/internal/pkg/homebox"
)

func day(m time.Month, d int) time.Time { return time.Date(2026, m, d, 12, 0, 0, 0, time.UTC) }

func buy(item string, at time.Time, qty, price float64) Purchase {
	return Purchase{ItemID: item, At: at, Quantity: qty, UnitPrice: &price}
}

// weigh is a purchase of qty pieces weighing kg together, at a price per kg.
func weigh(item string, at time.Time, qty, kg, perKg float64) Purchase {
	p := buy(item, at, qty, perKg*kg/qty)
	p.Measure, p.MeasureUnit = &kg, "kg"
	return p
}

func priceService(bought ...Purchase) *Service {
	food := []homebox.Tag{{ID: "food"}}
	svc := NewService(&fakeRepo{bought: bought}, &fakeHomebox{
		tags: []homebox.Tag{{ID: "food", Name: "Food"}},
		entities: []homebox.EntitySummary{
			{ID: "coffee", Name: "Coffee", Tags: food},
			{ID: "meat", Name: "Meat", Tags: food},
			{ID: "tea", Name: "Tea", Tags: food},
			{ID: "tape", Name: "Tape"},
		},
	}, "eur")
	svc.now = func() time.Time { return day(5, 1) }
	return svc
}

func monthly(metric Metric) Query {
	return Query{Metric: metric, Interval: IntervalMonth, From: day(1, 1), To: day(4, 30)}
}

func TestPriceIsWeightedAndRepeated(t *testing.T) {
	q := monthly(MetricPrice)
	q.Items = []string{"coffee"}
	chart, err := priceService(buy("coffee", day(2, 1), 1, 10), buy("coffee", day(2, 9), 3, 8), buy("coffee", day(4, 1), 1, 9)).
		Series(context.Background(), q)
	require.NoError(t, err)

	assert.Equal(t, "EUR", chart.Currency)
	require.Len(t, chart.Series, 1)
	s := chart.Series[0]
	assert.Equal(t, UnitItem, s.Unit)
	require.Len(t, s.Points, 3, "no point before the first purchase")
	assert.Equal(t, []float64{8.5, 8.5, 9}, pointValues(s))
}

func TestPriceStartsFromLastKnownPrice(t *testing.T) {
	q := monthly(MetricPrice)
	q.Items = []string{"coffee"}
	before := day(12, 1).AddDate(-1, 0, 0)
	chart, err := priceService(buy("coffee", before.AddDate(0, -3, 0), 1, 5), buy("coffee", before, 1, 7), buy("coffee", day(3, 1), 1, 8)).
		Series(context.Background(), q)
	require.NoError(t, err)
	assert.Equal(t, []float64{7, 7, 8, 8}, pointValues(chart.Series[0]))
}

func TestPricePerKg(t *testing.T) {
	// The tray price doubles only because the second tray is twice as heavy.
	noWeight := buy("meat", day(3, 1), 1, 6)
	q := monthly(MetricPrice)
	q.Items = []string{"meat"}
	svc := priceService(weigh("meat", day(1, 5), 1, 0.5, 8), weigh("meat", day(2, 5), 1, 1, 8), noWeight, weigh("meat", day(4, 5), 2, 1.5, 10))
	chart, err := svc.Series(context.Background(), q)
	require.NoError(t, err)

	s := chart.Series[0]
	assert.Equal(t, "kg", s.Unit)
	assert.InDeltaSlice(t, []float64{8, 8, 8, 10}, pointValues(s), 1e-9)
	changes, err := svc.PriceChanges(context.Background(), ChangesQuery{From: day(1, 1)})
	require.NoError(t, err)
	assert.Equal(t, &Skipped{OtherUnit: 1}, changes.Skipped, "a purchase without weight can't be compared")
}

func TestPriceSkipsOtherCurrenciesAndUnpriced(t *testing.T) {
	usd := buy("coffee", day(1, 6), 1, 99)
	usd.Currency = "USD"
	eur := buy("coffee", day(1, 7), 1, 10)
	eur.Currency = "EUR"
	old := usd
	old.At = day(1, 1).AddDate(-1, 0, 0)
	unpriced := Purchase{ItemID: "coffee", At: day(1, 8), Quantity: 1}
	svc := priceService(old, buy("coffee", day(1, 5), 1, 12), usd, eur, unpriced, buy("coffee", day(1, 9), 1, 0))

	q := monthly(MetricPrice)
	q.Items = []string{"coffee"}
	chart, err := svc.Series(context.Background(), q)
	require.NoError(t, err)
	assert.Equal(t, 11.0, chart.Series[0].Points[0].V, "no currency means the default one")
	changes, err := svc.PriceChanges(context.Background(), ChangesQuery{From: day(1, 1)})
	require.NoError(t, err)
	assert.Equal(t, &Skipped{NoPrice: 2, OtherCurrency: 1}, changes.Skipped, "purchases before the range don't count")

	q.Currency = "usd"
	chart, err = svc.Series(context.Background(), q)
	require.NoError(t, err)
	assert.Equal(t, 99.0, chart.Series[0].Points[0].V)
}

func TestPriceIndex(t *testing.T) {
	index := func(groupBy GroupBy, bought ...Purchase) Series {
		q := monthly(MetricPriceIndex)
		q.Categories, q.GroupBy = []string{"food"}, groupBy
		chart, err := priceService(bought...).Series(context.Background(), q)
		require.NoError(t, err)
		return chart.Series[0]
	}

	t.Run("weights changes by spend", func(t *testing.T) {
		// Coffee is 60% of spend and rises 20%, tea stays the same.
		s := index(GroupByCategory, buy("coffee", day(1, 5), 3, 10), buy("tea", day(1, 5), 8, 5), buy("coffee", day(2, 5), 2.5, 12))
		assert.Equal(t, "Food", s.Name)
		assert.Equal(t, KindCategory, s.Kind)
		assert.InDeltaSlice(t, []float64{100, 111.56, 111.56, 111.56}, pointValues(s), 0.01)
	})

	t.Run("a temporary discount leaves no trace", func(t *testing.T) {
		s := index(GroupByCategory, buy("coffee", day(1, 5), 1, 10), buy("tea", day(1, 5), 4, 5), buy("coffee", day(2, 5), 1, 5), buy("coffee", day(3, 5), 1, 10))
		assert.InDelta(t, 100, s.Points[2].V, 1e-9)
		assert.Less(t, s.Points[1].V, 100.0)
	})

	t.Run("a new item does not move the index", func(t *testing.T) {
		s := index(GroupByTotal, buy("tea", day(1, 5), 1, 5), buy("coffee", day(3, 5), 1, 500))
		assert.Equal(t, KindTotal, s.Kind)
		assert.InDeltaSlice(t, []float64{100, 100, 100, 100}, pointValues(s), 1e-9)
	})
}

func TestPriceValidation(t *testing.T) {
	svc := priceService()
	for name, q := range map[string]Query{
		"price by category":        {Metric: MetricPrice, GroupBy: GroupByCategory, Categories: []string{"food"}},
		"currency for consumption": {Metric: MetricConsumed, Currency: "EUR", Items: []string{"tea"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.Series(context.Background(), q)
			assert.ErrorAs(t, err, new(*ValidationError))
		})
	}

	chart, err := svc.Series(context.Background(), Query{Metric: MetricPrice, Categories: []string{AllCategories}})
	require.NoError(t, err)
	assert.Equal(t, GroupByItem, chart.GroupBy)
	require.Len(t, chart.Series, 3)
	assert.NotNil(t, chart.Series[0].Points, "encodes as an empty list")
}

func TestPriceChanges(t *testing.T) {
	last := day(12, 1).AddDate(-1, 0, 0)
	svc := priceService(
		buy("coffee", last, 1, 10), buy("coffee", day(2, 1), 1, 15), buy("coffee", day(3, 1), 1, 12),
		buy("tape", day(1, 5), 1, 4), buy("tape", day(3, 5), 1, 2),
		weigh("meat", day(1, 5), 1, 0.5, 8), weigh("meat", day(2, 5), 1, 1, 8),
		buy("tea", day(3, 1), 1, 5),
	)

	res, err := svc.PriceChanges(context.Background(), ChangesQuery{From: day(1, 1)})
	require.NoError(t, err)
	assert.Nil(t, res.Skipped)
	require.Len(t, res.Items, 3, "an item bought once has nothing to compare")

	assert.Equal(t, "Tape", res.Items[0].Name, "untagged items are included; biggest change first")
	assert.Equal(t, -50.0, res.Items[0].ChangePercent)

	coffee := res.Items[1]
	assert.Equal(t, 20.0, coffee.ChangePercent)
	assert.Equal(t, last, coffee.First.At, "compared with the last purchase before the range")
	assert.Equal(t, 15.0, coffee.Highest.Price)
	assert.Equal(t, 10.0, coffee.Lowest.Price)
	assert.Equal(t, 3, coffee.Purchases)

	assert.Equal(t, "kg", res.Items[2].Unit)
	assert.Zero(t, res.Items[2].ChangePercent)

	res, err = svc.PriceChanges(context.Background(), ChangesQuery{From: day(1, 1), Direction: DirectionUp, Categories: []string{"food"}, Limit: 1})
	require.NoError(t, err)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "coffee", res.Items[0].ItemID)

	_, err = svc.PriceChanges(context.Background(), ChangesQuery{Direction: "sideways"})
	assert.ErrorAs(t, err, new(*ValidationError))
}
