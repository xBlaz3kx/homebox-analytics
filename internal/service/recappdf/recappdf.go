// Package recappdf draws a yearly recap as a PDF with one slide per topic.
package recappdf

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/xBlaz3kx/homebox-analytics/internal/service/analytics"
)

const (
	dateLayout = "2 January 2006"

	// The left column has the headline, the right one a list or chart.
	leftWidth  = 120.0
	rightX     = 160.0
	rightWidth = pageWidth - margin - rightX

	maxRows = 8
)

// Render writes the recap as a PDF. Topics without data get no slide.
func Render(w io.Writer, r *analytics.Recap) error {
	c, err := newCanvas()
	if err != nil {
		return fmt.Errorf("load font: %w", err)
	}
	c.pdf.SetTitle(fmt.Sprintf("Household recap %d", r.Year), true)

	d := &deck{canvas: c, recap: r}
	d.cover()
	d.newItems()
	d.consumption()
	for _, s := range r.Spend {
		d.spend(s)
	}
	d.trends()
	return c.pdf.Output(w)
}

type deck struct {
	*canvas
	recap *analytics.Recap
}

func (d *deck) empty() bool {
	r := d.recap
	return r.NewItems.Count == 0 && r.Consumption.Items == 0 && len(r.Spend) == 0
}

func (d *deck) cover() {
	r := d.recap
	d.page(themeCover)
	d.text(margin, 38, 280, "Your household in", style{regular, 28, white, "L"})
	d.headline(margin, 52, 280, strconv.Itoa(r.Year), 150)

	end := r.To
	if r.Complete {
		end = end.AddDate(0, 0, -1) // To is exclusive
	}
	y := 128.0
	d.text(margin, y, 280, dates(r.From, end), style{regular, 18, white, "L"})
	switch {
	case d.empty():
		d.text(margin, y+12, 280, "Nothing was recorded this year.", style{regular, 14, d.theme.muted, "L"})
	case r.TrackedFrom != nil && r.TrackedFrom.After(r.From):
		d.text(margin, y+12, 280, "Purchases and consumption are recorded from "+r.TrackedFrom.Format(dateLayout)+".", style{regular, 14, d.theme.muted, "L"})
	}
}

// slide starts a page with a title and the headline column. Details go below the caption.
func (d *deck) slide(t theme, title, headline, caption string, details ...string) {
	d.page(t)
	d.text(margin, 16, 280, title, style{bold, 16, white, "L"})
	d.headline(margin, 48, leftWidth, headline, 72)
	y := d.paragraph(margin, 84, leftWidth, caption, style{regular, 18, white, "L"})
	for _, s := range details {
		if s != "" {
			y = d.paragraph(margin, y+3, leftWidth, s, style{regular, 14, d.theme.muted, "L"})
		}
	}
}

func (d *deck) footnote(s string) {
	d.text(margin, 163, 280, s, style{regular, 12, d.theme.muted, "L"})
}

// row is a line of a ranked list. Share is the length of its bar, from 0 to 1.
type row struct {
	name, value, note string
	share             float64
}

func (d *deck) list(title string, rows []row) {
	d.text(rightX, 34, rightWidth, title, style{bold, 13, d.theme.muted, "L"})
	rows = rows[:min(len(rows), maxRows)]
	// Five rows fill the column; more are drawn closer together.
	step := min(23, 118/float64(len(rows)))
	scale := math.Min(1, step/20)
	for i, r := range rows {
		y := 44 + float64(i)*step
		const valueWidth = 52.0
		d.text(rightX, y, rightWidth-valueWidth-3, r.name, style{bold, 15 * scale, white, "L"})
		d.text(pageWidth-margin-valueWidth, y, valueWidth, r.value, style{bold, 15 * scale, d.theme.accent, "R"})
		barY := y + lineHeight(15*scale) + 0.5
		if r.share > 0 {
			d.rect(rightX, barY, math.Max(2, rightWidth*math.Min(1, r.share)), 2.4*scale, 1.2, d.theme.accent)
		}
		if r.note != "" {
			d.text(rightX, barY+2.8*scale, rightWidth, r.note, style{regular, 12 * scale, d.theme.muted, "L"})
		}
	}
}

func (d *deck) newItems() {
	n := d.recap.NewItems
	if n.Count == 0 {
		return
	}
	detail := "None were added the year before."
	if n.Trend.Previous > 0 {
		detail = fmt.Sprintf("%s the year before (%s).", number(n.Trend.Previous), percent(n.Trend.ChangePercent))
	}
	d.slide(themeItems, "New in the inventory", number(float64(n.Count)), plural(n.Count, "new item", "new items"), detail)

	rows := make([]row, len(n.Categories))
	for i, c := range n.Categories {
		rows[i] = row{name: c.Name, value: number(float64(c.Count)), share: float64(c.Count) / float64(n.Categories[0].Count)}
	}
	d.list("By category", rows)
}

func (d *deck) consumption() {
	c := d.recap.Consumption
	if len(c.Top) == 0 {
		return
	}
	top := c.Top[0]
	d.slide(themeUsed, "Most used", top.Name,
		fmt.Sprintf("%s used, more than anything else", number(top.Quantity)),
		fmt.Sprintf("You used %d different %s, %s in total.", c.Items, plural(c.Items, "item", "items"), times(c.Times)))

	rows := make([]row, len(c.Top))
	for i, u := range c.Top {
		rows[i] = row{name: u.Name, value: number(u.Quantity), share: u.Quantity / top.Quantity,
			note: join("used "+times(u.Times), movement(u.Trend))}
	}
	d.list(fmt.Sprintf("Top %d consumables", len(rows)), rows)
	d.footnote("Ranked by quantity, in the unit each item is counted in.")

	pairs := make([]pair, len(c.ByCategory))
	for i, cat := range c.ByCategory {
		pairs[i] = pair{cat.Name, cat.TopItem.Name, number(cat.TopItem.Quantity)}
	}
	d.byCategory(themeUsed, "Most used in each category", pairs)
}

func (d *deck) spend(s analytics.Spend) {
	if s.Total <= 0 || len(s.TopItems) == 0 {
		return
	}
	suffix := ""
	if len(d.recap.Spend) > 1 {
		suffix = " in " + s.Currency
	}
	amount := func(v float64) string { return money(v, s.Currency) }
	entries := func(es []analytics.SpendEntry) []row {
		rows := make([]row, len(es))
		for i, e := range es {
			rows[i] = row{name: e.Name, value: amount(e.Total), share: e.Total / es[0].Total,
				note: join(number(e.SharePercent)+"% of spend", movement(e.Trend))}
		}
		return rows
	}

	homebox := ""
	if s.Homebox > 0 {
		homebox = amount(s.Homebox) + " of it comes from purchase prices in Homebox."
	}
	top := s.TopItems[0]
	d.slide(themeSpend, "Biggest spend"+suffix, top.Name, amount(top.Total)+", your biggest spend",
		"You spent "+amount(s.Total)+" in total.", homebox)
	d.list(fmt.Sprintf("Top %d items", len(s.TopItems)), entries(s.TopItems))
	if n := d.recap.Purchases.Unpriced; n > 0 {
		d.footnote(fmt.Sprintf("%d %s recorded without a price and not included.", n, plural(n, "purchase was", "purchases were")))
	}

	category := s.TopCategories[0]
	d.slide(themeCategory, "Biggest category"+suffix, category.Name, amount(category.Total)+", your biggest category")
	d.list(fmt.Sprintf("Top %d categories", len(s.TopCategories)), entries(s.TopCategories))
	d.footnote("Items with several tags count in each of their categories.")

	pairs := make([]pair, len(s.ByCategory))
	for i, cat := range s.ByCategory {
		pairs[i] = pair{cat.Name, cat.TopItem.Name, amount(cat.TopItem.Total)}
	}
	d.byCategory(themeCategory, "Biggest spend in each category"+suffix, pairs)
	d.months(s, suffix)
}

type pair struct{ category, item, value string }

// byCategory lists one item per category in two columns.
func (d *deck) byCategory(t theme, title string, pairs []pair) {
	const perColumn, columnWidth, gap = 7, 130.0, 20.0
	if len(pairs) < 2 {
		return // the same item as on the previous slide
	}
	d.page(t)
	d.text(margin, 16, 280, title, style{bold, 16, white, "L"})
	shown := pairs[:min(len(pairs), 2*perColumn)]
	for i, p := range shown {
		x := margin + float64(i/perColumn)*(columnWidth+gap)
		y := 36 + float64(i%perColumn)*18
		d.text(x, y, columnWidth, p.category, style{regular, 12, d.theme.muted, "L"})
		d.text(x, y+5.5, columnWidth-47, p.item, style{bold, 17, white, "L"})
		d.text(x+columnWidth-45, y+5.5, 45, p.value, style{bold, 17, d.theme.accent, "R"})
	}
	if more := len(pairs) - len(shown); more > 0 {
		d.footnote(fmt.Sprintf("And %d more %s.", more, plural(more, "category", "categories")))
	}
}

func (d *deck) months(s analytics.Spend, suffix string) {
	highest, compared := 0.0, false
	var busiest analytics.MonthSpend
	for _, m := range s.Months {
		highest = math.Max(highest, m.Total)
		if m.Previous != nil {
			compared = true
			highest = math.Max(highest, *m.Previous)
		}
		if m.Month == s.BusiestMonth {
			busiest = m
		}
	}
	if highest <= 0 {
		return
	}

	d.slide(themeMonths, "Spend by month"+suffix, monthName(s.BusiestMonth), money(busiest.Total, s.Currency)+", your busiest month")

	const bottom, height = 145.0, 85.0
	slot := rightWidth / 12
	last := rgb{100, 116, 139}
	for i, m := range s.Months {
		x := rightX + float64(i)*slot
		width := slot * 0.7
		if compared {
			width = slot * 0.4
			if m.Previous != nil && *m.Previous > 0 {
				h := math.Max(0.5, height**m.Previous/highest)
				d.rect(x, bottom-h, width, h, 0, last)
			}
			x += width
		}
		if m.Total > 0 {
			h := math.Max(0.5, height*m.Total/highest)
			d.rect(x, bottom-h, width, h, 0, d.theme.accent)
		}
		d.text(rightX+float64(i)*slot, bottom+2, slot*0.8, monthName(m.Month)[:3], style{regular, 9, d.theme.muted, "C"})
	}
	if compared {
		d.rect(rightX, 38, 4, 4, 0, d.theme.accent)
		d.text(rightX+6, 37.5, 30, strconv.Itoa(d.recap.Year), style{regular, 11, white, "L"})
		d.rect(rightX+30, 38, 4, 4, 0, last)
		d.text(rightX+36, 37.5, 30, strconv.Itoa(d.recap.Year-1), style{regular, 11, white, "L"})
	}
}

// trends shows the totals and biggest movers. Without history of the previous year there is none.
func (d *deck) trends() {
	c := d.recap.Compared
	if c == nil {
		return
	}
	type fact struct{ label, name, change, detail string }
	var facts []fact
	add := func(label string, m *analytics.Mover, format func(float64) string) {
		if m == nil {
			return
		}
		t := m.Trend
		facts = append(facts, fact{label, m.Name, changeText(t), format(t.Previous) + " to " + format(t.Current)})
	}
	for _, s := range d.recap.Spend {
		if s.Trend == nil {
			continue
		}
		amount := func(v float64) string { return money(v, s.Currency) }
		if s.Trend.Current > 0 || s.Trend.Previous > 0 {
			facts = append(facts, fact{"Total spend", amount(s.Trend.Current), changeText(*s.Trend), "was " + amount(s.Trend.Previous)})
		}
		if m := s.CategoryMovers; m != nil {
			add("Category that grew most", m.Up, amount)
			add("Category that shrank most", m.Down, amount)
		}
	}
	if m := d.recap.Consumption.Movers; m != nil {
		add("Consumption that rose most", m.Up, number)
		add("Consumption that fell most", m.Down, number)
	}
	if len(facts) == 0 {
		return
	}

	d.page(themeTrends)
	d.text(margin, 16, 280, fmt.Sprintf("Compared with %d", d.recap.Year-1), style{bold, 16, white, "L"})
	const perColumn, columnWidth, gap = 3, 130.0, 20.0
	for i, f := range facts[:min(len(facts), 2*perColumn)] {
		x := margin + float64(i/perColumn)*(columnWidth+gap)
		y := 38 + float64(i%perColumn)*41
		d.text(x, y, columnWidth, f.label, style{regular, 13, d.theme.muted, "L"})
		d.text(x, y+6, columnWidth-45, f.name, style{bold, 22, white, "L"})
		d.text(x+columnWidth-43, y+6, 43, f.change, style{bold, 22, d.theme.accent, "R"})
		d.text(x, y+17, columnWidth, f.detail, style{regular, 13, d.theme.muted, "L"})
	}
	if c.From.After(d.recap.From) || !d.recap.Complete {
		end := c.To
		if d.recap.Complete {
			end = end.AddDate(0, 0, -1)
		}
		d.footnote("Only " + strings.TrimSuffix(dates(c.From, end), " "+strconv.Itoa(d.recap.Year)) + " is compared, in both years.")
	}
}

// --- Wording ---

func dates(from, to time.Time) string {
	layout := dateLayout
	if from.Year() == to.Year() {
		layout = "2 January"
	}
	return from.Format(layout) + " – " + to.Format(dateLayout)
}

func monthName(month string) string {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return month
	}
	return t.Month().String()
}

func movement(t *analytics.Trend) string {
	if t == nil {
		return ""
	}
	switch t.Movement {
	case analytics.MovementUp:
		return fmt.Sprintf("up from number %d", t.PreviousRank)
	case analytics.MovementDown:
		return fmt.Sprintf("down from number %d", t.PreviousRank)
	case analytics.MovementSame:
		return "same place as last year"
	case analytics.MovementNew:
		return "new in the top list"
	}
	return ""
}

func changeText(t analytics.Trend) string {
	if t.ChangePercent == nil {
		return "new"
	}
	return percent(t.ChangePercent)
}

func percent(v *float64) string {
	if v == nil {
		return "new"
	}
	sign := ""
	if *v > 0 {
		sign = "+"
	}
	return sign + number(math.Round(*v)) + "%"
}

func times(n int) string {
	if n == 1 {
		return "once"
	}
	return number(float64(n)) + " times"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func join(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, ", ")
}

func money(v float64, currency string) string {
	return grouped(strconv.FormatFloat(v, 'f', 2, 64)) + " " + currency
}

// number shows up to two decimals.
func number(v float64) string {
	return grouped(strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64))
}

// grouped adds thousands separators.
func grouped(s string) string {
	whole, frac, hasFrac := strings.Cut(s, ".")
	sign := ""
	if strings.HasPrefix(whole, "-") {
		sign, whole = "-", whole[1:]
	}
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if hasFrac {
		whole += "." + frac
	}
	return sign + whole
}
