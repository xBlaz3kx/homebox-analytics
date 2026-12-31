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
	d.page()
	d.text(margin, 38, 280, "Your household in", style{regular, 28, black, "L"})
	d.headline(margin, 52, 280, strconv.Itoa(r.Year), 150)

	end := r.To
	if r.Complete {
		end = end.AddDate(0, 0, -1) // To is exclusive
	}
	y := 128.0
	d.text(margin, y, 280, dates(r.From, end), style{regular, 18, black, "L"})
	switch {
	case d.empty():
		d.text(margin, y+12, 280, "Nothing was recorded this year.", style{regular, 14, black, "L"})
	case r.TrackedFrom != nil && r.TrackedFrom.After(r.From):
		d.text(margin, y+12, 280, "Purchases and consumption are recorded from "+r.TrackedFrom.Format(dateLayout)+".", style{regular, 14, black, "L"})
	}
}

// slide starts a page with a title and the headline column, and returns the y below the caption.
func (d *deck) slide(title, headline, caption string, details ...string) float64 {
	d.page()
	d.text(margin, 16, 280, title, style{bold, 14, black, "L"})
	d.headline(margin, 48, leftWidth, headline, 72)
	y := d.paragraph(margin, 84, leftWidth, caption, style{regular, 18, black, "L"})
	for _, s := range details {
		if s != "" {
			y = d.paragraph(margin, y+3, leftWidth, s, style{regular, 13, black, "L"})
		}
	}
	return y
}

func (d *deck) footnote(notes ...string) {
	d.text(margin, 163, 280, strings.TrimSpace(strings.Join(notes, " ")), style{regular, 11, black, "L"})
}

// comparedNote names the dates behind the changes when they cover less than the whole year.
func (d *deck) comparedNote() string {
	c := d.recap.Compared
	if c == nil || (!c.From.After(d.recap.From) && d.recap.Complete) {
		return ""
	}
	end := c.To
	if d.recap.Complete {
		end = end.AddDate(0, 0, -1) // To is exclusive
	}
	return "Changes compare only " + strings.TrimSuffix(dates(c.From, end), " "+strconv.Itoa(d.recap.Year)) + " of both years."
}

// row is a line of a ranked list. Share is the length of its bar, from 0 to 1, and trend its colour:
// blue without a change.
type row struct {
	name, value, note string
	share             float64
	trend             *analytics.Trend
}

func (d *deck) list(title string, rows []row) {
	d.text(rightX, 34, rightWidth, title, style{regular, 12, black, "L"})
	rows = rows[:min(len(rows), maxRows)]
	// Five rows fill the column; more are drawn closer together.
	step := min(23, 118/float64(len(rows)))
	scale := math.Min(1, step/20)
	for i, r := range rows {
		y := 44 + float64(i)*step
		const valueWidth, changeWidth = 52.0, 30.0
		d.text(rightX, y, rightWidth-valueWidth-3, r.name, style{bold, 15 * scale, black, "L"})
		d.text(pageWidth-margin-valueWidth, y, valueWidth, r.value, style{regular, 15 * scale, black, "R"})
		barY := y + lineHeight(15*scale) + 0.8*scale
		if r.share > 0 {
			color := blue
			if r.trend != nil && changeColor(*r.trend) != black {
				color = changeColor(*r.trend)
			}
			d.bar(rightX, barY, math.Max(1, rightWidth*math.Min(1, r.share)), 1.6*scale, color)
		}
		noteY := barY + 2.6*scale
		d.text(rightX, noteY, rightWidth-changeWidth-3, r.note, style{regular, 12 * scale, black, "L"})
		if r.trend != nil {
			d.text(pageWidth-margin-changeWidth, noteY, changeWidth, changeText(*r.trend), style{bold, 12 * scale, changeColor(*r.trend), "R"})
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
		detail = number(n.Trend.Previous) + " the year before."
	}
	y := d.slide("New in the inventory", number(float64(n.Count)), plural(n.Count, "new item", "new items"), detail)
	if n.Trend.Previous > 0 {
		d.text(margin, y+3, leftWidth, changeText(n.Trend), style{bold, 22, changeColor(n.Trend), "L"})
	}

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
	d.slide("Most used", top.Name,
		fmt.Sprintf("%s used, more than anything else", number(top.Quantity)),
		fmt.Sprintf("You used %d different %s, %s in total.", c.Items, plural(c.Items, "item", "items"), times(c.Times)))

	rows := make([]row, len(c.Top))
	for i, u := range c.Top {
		rows[i] = row{name: u.Name, value: number(u.Quantity), share: u.Quantity / top.Quantity,
			note: join("used "+times(u.Times), movement(u.Trend)), trend: u.Trend}
	}
	d.list(fmt.Sprintf("Top %d consumables", len(rows)), rows)
	d.footnote("Ranked by quantity, in the unit each item is counted in.", d.comparedNote())

	pairs := make([]pair, len(c.ByCategory))
	for i, cat := range c.ByCategory {
		pairs[i] = pair{cat.Name, cat.TopItem.Name, number(cat.TopItem.Quantity)}
	}
	d.byCategory("Most used in each category", "Quantity", pairs)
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
				note: join(number(e.SharePercent)+"% of spend", movement(e.Trend)), trend: e.Trend}
		}
		return rows
	}

	homebox := ""
	if s.Homebox > 0 {
		homebox = amount(s.Homebox) + " of it comes from purchase prices in Homebox."
	}
	top := s.TopItems[0]
	d.slide("Biggest spend"+suffix, top.Name, amount(top.Total)+", your biggest spend",
		"You spent "+amount(s.Total)+" in total.", homebox)
	d.list(fmt.Sprintf("Top %d items", len(s.TopItems)), entries(s.TopItems))
	unpriced := ""
	if n := d.recap.Purchases.Unpriced; n > 0 {
		unpriced = fmt.Sprintf("%d %s recorded without a price and not included.", n, plural(n, "purchase was", "purchases were"))
	}
	d.footnote(unpriced, d.comparedNote())

	category := s.TopCategories[0]
	d.slide("Biggest category"+suffix, category.Name, amount(category.Total)+", your biggest category")
	d.list(fmt.Sprintf("Top %d categories", len(s.TopCategories)), entries(s.TopCategories))
	d.footnote("Items with several tags count in each of their categories.", d.comparedNote())

	pairs := make([]pair, len(s.ByCategory))
	for i, cat := range s.ByCategory {
		pairs[i] = pair{cat.Name, cat.TopItem.Name, amount(cat.TopItem.Total)}
	}
	d.byCategory("Biggest spend in each category"+suffix, "Spend", pairs)
	d.months(s, suffix)
}

type column struct {
	title string
	width float64
	align string
}

type cell struct {
	text string
	// weight and color default to regular and black.
	weight string
	color  rgb
}

// table draws a framed table in the middle of the page and returns how many rows didn't fit.
func (d *deck) table(columns []column, rows [][]cell) int {
	const top, bottom, radius, maxTableRows = 30.0, 158.0, 3.0, 14
	shown := rows[:min(len(rows), maxTableRows)]
	height := min(18, (bottom-top)/float64(len(shown)+1))
	size := min(16, height*1.25)
	padding := min(6, height*0.4)

	width := 0.0
	for _, c := range columns {
		width += c.width
	}
	left := (pageWidth - width) / 2
	total := height * float64(len(shown)+1)
	y := top + (bottom-top-total)/2

	line := func(cells []cell, size float64) {
		x := left
		for i, c := range columns {
			inner := c.width - 2*padding
			size := size
			if c.align == "R" { // a figure is never cut short
				size = d.fit(cells[i].text, cells[i].weight, inner, size, 6)
			}
			d.text(x+padding, y+(height-lineHeight(size))/2, inner, cells[i].text, style{cells[i].weight, size, cells[i].color, c.align})
			x += c.width
		}
		y += height
	}

	frameY := y
	d.roundedTop(left, y, width, height, radius, blue)
	header := make([]cell, len(columns))
	for i, c := range columns {
		header[i] = cell{text: c.title, weight: bold, color: white}
	}
	line(header, size*0.8)
	for i, row := range shown {
		if i > 0 {
			d.bar(left, y, width, hairline, paleBlue)
		}
		line(row, size)
	}
	d.frame(left, frameY, width, total, radius)
	return len(rows) - len(shown)
}

type pair struct{ category, item, value string }

// byCategory is a table with one item per category.
func (d *deck) byCategory(title, valueTitle string, pairs []pair) {
	if len(pairs) < 2 {
		return // the same item as on the previous slide
	}
	d.page()
	d.text(margin, 16, 280, title, style{bold, 14, black, "L"})
	rows := make([][]cell, len(pairs))
	for i, p := range pairs {
		rows[i] = []cell{{text: p.category}, {text: p.item, weight: bold}, {text: p.value}}
	}
	if more := d.table([]column{{"Category", 90, "L"}, {"Item", 120, "L"}, {valueTitle, 70, "R"}}, rows); more > 0 {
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

	d.slide("Spend by month"+suffix, monthName(s.BusiestMonth), money(busiest.Total, s.Currency)+", your busiest month")

	const bottom, height = 145.0, 85.0
	slot := rightWidth / 12
	for i, m := range s.Months {
		x := rightX + float64(i)*slot
		width := slot * 0.7
		if compared {
			width = slot * 0.4
			if m.Previous != nil && *m.Previous > 0 {
				h := math.Max(0.5, height**m.Previous/highest)
				d.outline(x, bottom-h, width, h)
			}
			x += width
		}
		if m.Total > 0 {
			h := math.Max(0.5, height*m.Total/highest)
			d.bar(x, bottom-h, width, h, blue)
		}
		d.text(rightX+float64(i)*slot, bottom+2, slot*0.8, monthName(m.Month)[:3], style{regular, 9, black, "C"})
	}
	d.rule(rightX, bottom, rightWidth)
	if compared {
		d.bar(rightX, 38, 4, 4, blue)
		d.text(rightX+6, 37.5, 30, strconv.Itoa(d.recap.Year), style{regular, 11, black, "L"})
		d.outline(rightX+30, 38, 4, 4)
		d.text(rightX+36, 37.5, 30, strconv.Itoa(d.recap.Year-1), style{regular, 11, black, "L"})
	}
}

// trends shows the totals and biggest movers. Without history of the previous year there is none.
func (d *deck) trends() {
	if d.recap.Compared == nil {
		return
	}
	var rows [][]cell
	fact := func(label, name string, t analytics.Trend, format func(float64) string) {
		rows = append(rows, []cell{{text: label}, {text: name, weight: bold}, {text: format(t.Previous)}, {text: format(t.Current)},
			{text: changeText(t), weight: bold, color: changeColor(t)}})
	}
	add := func(label string, m *analytics.Mover, format func(float64) string) {
		if m != nil {
			fact(label, m.Name, m.Trend, format)
		}
	}
	for _, s := range d.recap.Spend {
		if s.Trend == nil {
			continue
		}
		amount := func(v float64) string { return money(v, s.Currency) }
		if s.Trend.Current > 0 || s.Trend.Previous > 0 {
			fact("Total spend", "All items", *s.Trend, amount)
		}
		if m := s.CategoryMovers; m != nil {
			add("Top spend rise", m.Up, amount)
			add("Top spend drop", m.Down, amount)
		}
	}
	if m := d.recap.Consumption.Movers; m != nil {
		add("Top use rise", m.Up, number)
		add("Top use drop", m.Down, number)
	}
	if len(rows) == 0 {
		return
	}

	d.page()
	d.text(margin, 16, 280, fmt.Sprintf("Compared with %d", d.recap.Year-1), style{bold, 14, black, "L"})
	d.table([]column{{"", 60, "L"}, {"Name", 68, "L"}, {strconv.Itoa(d.recap.Year - 1), 57, "R"}, {strconv.Itoa(d.recap.Year), 57, "R"}, {"Change", 38, "R"}}, rows)
	d.footnote(d.comparedNote())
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

// changeColor is green for more than the year before and red for less.
func changeColor(t analytics.Trend) rgb {
	switch {
	case changeText(t) == "0%":
		return black
	case t.Change < 0:
		return red
	}
	return green
}

func percent(v *float64) string {
	if v == nil {
		return "new"
	}
	switch rounded := math.Round(*v); {
	case rounded == 0:
		return "0%" // never +0% or -0%
	case rounded > 0:
		return "+" + number(rounded) + "%"
	default:
		return number(rounded) + "%"
	}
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
