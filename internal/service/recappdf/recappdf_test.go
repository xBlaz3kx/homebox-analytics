package recappdf

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xBlaz3kx/homebox-analytics/internal/service/analytics"
)

func subject(name string) analytics.Subject { return analytics.Subject{ID: name, Name: name} }

func trend(current, previous float64, m analytics.Movement, previousRank int) *analytics.Trend {
	t := &analytics.Trend{Current: current, Previous: previous, Change: current - previous, Movement: m, PreviousRank: previousRank}
	if previous > 0 {
		pct := (current/previous - 1) * 100
		t.ChangePercent = &pct
	}
	return t
}

func entry(name string, total, share float64, t *analytics.Trend) analytics.SpendEntry {
	return analytics.SpendEntry{Subject: subject(name), Amount: analytics.Amount{Total: total, Logged: total}, SharePercent: share, Trend: t}
}

func used(name string, quantity float64, times int, t *analytics.Trend) analytics.Used {
	return analytics.Used{Subject: subject(name), Quantity: quantity, Times: times, Trend: t}
}

func full() *analytics.Recap {
	from := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	tracked := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	r := &analytics.Recap{
		Year: 2027, From: from, To: from.AddDate(1, 0, 0), Complete: true, TrackedFrom: &tracked,
		Compared:  &analytics.Compared{From: tracked.AddDate(1, 0, 0), To: from.AddDate(1, 0, 0), PreviousFrom: tracked, PreviousTo: from},
		Purchases: analytics.Purchased{Count: 240, Unpriced: 3},
		NewItems: analytics.NewItems{Count: 48, Trend: *trend(48, 31, "", 0), Categories: []analytics.CategoryCount{
			{Subject: subject("Živila"), Count: 21}, {Subject: subject("Čistila"), Count: 12}, {Subject: subject("Orodje"), Count: 9}, {Subject: subject("Uncategorized"), Count: 6},
		}},
		Consumption: analytics.Consumption{Items: 37, Times: 412,
			Top: []analytics.Used{
				used("Coffee beans", 41, 41, trend(41, 30, analytics.MovementSame, 1)),
				used("Pasta Barilla Spaghetti n.5, wholegrain, family pack 1 kg", 33.5, 30, trend(33, 10, analytics.MovementUp, 4)),
				used("Milk ☕🥛", 28, 28, trend(28, 0, analytics.MovementNew, 0)),
				used("Dishwasher tablets", 20, 20, trend(20, 25, analytics.MovementDown, 2)),
				used("Šampon", 9, 1, nil),
			},
			ByCategory: []analytics.CategoryUsed{
				{Subject: subject("Čistila"), TopItem: used("Dishwasher tablets", 20, 20, nil)}, {Subject: subject("Živila"), TopItem: used("Coffee beans", 41, 41, nil)},
			},
			Movers: &analytics.Movers{Up: &analytics.Mover{Subject: subject("Pasta"), Trend: *trend(33, 10, "", 0)}, Down: &analytics.Mover{Subject: subject("Dishwasher tablets"), Trend: *trend(20, 25, "", 0)}},
		},
	}
	months := []analytics.MonthSpend{}
	for i, v := range []float64{210, 180, 240, 0, 320, 150, 90, 410, 200, 260, 1290.5, 380} {
		m := analytics.MonthSpend{Month: from.AddDate(0, i, 0).Format("2006-01"), Total: v}
		if i > 5 {
			p := v*0.7 + 40
			m.Previous = &p
		}
		months = append(months, m)
	}
	r.Spend = []analytics.Spend{{
		Currency: "EUR", Amount: analytics.Amount{Total: 3730.5, Logged: 2831.5, Homebox: 899}, Trend: trend(1670, 1200, "", 0),
		TopItems: []analytics.SpendEntry{
			entry("Television", 899, 24.1, trend(899, 0, analytics.MovementNew, 0)), entry("Coffee beans", 512.3, 13.7, trend(512, 400, analytics.MovementDown, 1)),
			entry("Olive oil", 188, 5, nil), entry("Cheese", 150.2, 4, nil), entry("Washing powder", 121, 3.2, nil),
		},
		TopCategories: []analytics.SpendEntry{
			entry("Živila", 1804.4, 48.4, trend(1804, 1700, analytics.MovementSame, 1)), entry("Electronics", 899, 24.1, nil), entry("Čistila", 402, 10.8, nil),
		},
		ByCategory: []analytics.CategorySpend{
			{Subject: subject("Čistila"), TopItem: entry("Washing powder", 121, 3, nil)}, {Subject: subject("Electronics"), TopItem: entry("Television", 899, 24, nil)}, {Subject: subject("Živila"), TopItem: entry("Coffee beans", 512.3, 14, nil)},
		},
		CategoryMovers: &analytics.Movers{Up: &analytics.Mover{Subject: subject("Electronics"), Trend: *trend(899, 0, "", 0)}, Down: &analytics.Mover{Subject: subject("Orodje"), Trend: *trend(20, 180, "", 0)}},
		Months:         months, BusiestMonth: "2027-11",
	}}
	return r
}

var pageObject = regexp.MustCompile(`/Type /Page\b`)

func render(t *testing.T, r *analytics.Recap) (pages int, pdf []byte) {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, Render(&buf, r))
	require.True(t, bytes.HasPrefix(buf.Bytes(), []byte("%PDF-")))
	return len(pageObject.FindAll(buf.Bytes(), -1)), buf.Bytes()
}

func TestRender(t *testing.T) {
	pages, pdf := render(t, full())
	assert.Equal(t, 9, pages)

	// RECAP_PDF=/tmp/recap.pdf go test ./internal/service/recappdf writes the sample for a look, and
	// RECAP_PDF_LONG the one with overlong lists.
	if path := os.Getenv("RECAP_PDF"); path != "" {
		require.NoError(t, os.WriteFile(path, pdf, 0o600))
	}
}

func TestRenderSkipsTopicsWithoutData(t *testing.T) {
	empty := &analytics.Recap{Year: 2026, From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), Complete: true}
	pages, _ := render(t, empty)
	assert.Equal(t, 1, pages, "only the cover")

	r := full()
	r.Compared, r.Consumption = nil, analytics.Consumption{}
	pages, _ = render(t, r)
	assert.Equal(t, 6, pages)
}

func TestRenderManyRowsAndOddNames(t *testing.T) {
	r := full()
	top := r.Spend[0].TopItems
	for len(top) < 50 {
		top = append(top, entry(strings.Repeat("日本🍜 long name ", 20), 1, 0.1, nil))
	}
	r.Spend[0].TopItems = top
	r.Consumption.Top[0].Name = "🍜"
	for len(r.Consumption.ByCategory) < 20 {
		r.Consumption.ByCategory = append(r.Consumption.ByCategory, r.Consumption.ByCategory[0])
	}
	r.Spend = append(r.Spend, analytics.Spend{Currency: "USD", Amount: analytics.Amount{Total: 5},
		TopItems: top[:1], TopCategories: top[:1], Months: []analytics.MonthSpend{{Month: "2027-01", Total: 5}}, BusiestMonth: "2027-01"})
	r.Spend[0].Trend = trend(1234567.5, 1000, "", 0)
	_, pdf := render(t, r)
	if path := os.Getenv("RECAP_PDF_LONG"); path != "" {
		require.NoError(t, os.WriteFile(path, pdf, 0o600))
	}
}

func TestWording(t *testing.T) {
	assert.Equal(t, "1,234,567.50 EUR", money(1234567.5, "EUR"))
	assert.Equal(t, "999.00 EUR", money(999, "EUR"))
	assert.Equal(t, "0.33", number(1.0/3))
	assert.Equal(t, "-1,200", number(-1200))
	up := 12.4
	assert.Equal(t, "+12%", percent(&up))
	assert.Equal(t, "1 January – 31 December 2026", dates(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)))
}

func TestChangeColor(t *testing.T) {
	assert.Equal(t, green, changeColor(*trend(12, 10, "", 0)))
	assert.Equal(t, red, changeColor(*trend(8, 10, "", 0)))
	assert.Equal(t, green, changeColor(*trend(5, 0, "", 0)), "new")
	assert.Equal(t, black, changeColor(*trend(10, 10, "", 0)))
	assert.Equal(t, black, changeColor(*trend(999, 1000, "", 0)), "shown as 0%")
	assert.Equal(t, black, changeColor(*trend(1001, 1000, "", 0)), "shown as 0%")
}
