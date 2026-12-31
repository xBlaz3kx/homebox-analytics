package recappdf

import (
	_ "embed"
	"strings"

	"codeberg.org/go-pdf/fpdf"
	"golang.org/x/image/font/sfnt"
)

// Inter 4.1, under the SIL Open Font License in fonts/LICENSE.txt.
var (
	//go:embed fonts/Inter-Regular.ttf
	interRegular []byte
	//go:embed fonts/Inter-Bold.ttf
	interBold []byte
)

// Pages are 16:9 slides, in millimetres.
const (
	pageWidth  = 320.0
	pageHeight = 180.0
	margin     = 20.0

	regular = ""
	bold    = "B"
	font    = "Inter"
)

type rgb struct{ r, g, b int }

// The slides are black on white, with one accent colour for headlines, charts and table headers.
// Green and red are only for changes against the previous year.
var (
	white = rgb{255, 255, 255}
	black = rgb{0, 0, 0}
	blue  = rgb{29, 78, 216}
	// paleBlue separates table rows.
	paleBlue = rgb{191, 208, 250}
	green    = rgb{21, 128, 61}
	red      = rgb{200, 30, 30}
)

const hairline = 0.25

// canvas draws text and shapes on slides. fpdf keeps the first error and ignores later calls, so
// errors are only checked on output.
type canvas struct {
	pdf    *fpdf.Fpdf
	glyphs *sfnt.Font
	buf    sfnt.Buffer
}

func newCanvas() (*canvas, error) {
	glyphs, err := sfnt.Parse(interRegular)
	if err != nil {
		return nil, err
	}
	pdf := fpdf.NewCustom(&fpdf.InitType{UnitStr: "mm", Size: fpdf.SizeType{Wd: pageWidth, Ht: pageHeight}})
	pdf.SetMargins(0, 0, 0)
	pdf.SetCellMargin(0)
	pdf.SetAutoPageBreak(false, 0)
	pdf.AddUTF8FontFromBytes(font, regular, interRegular)
	pdf.AddUTF8FontFromBytes(font, bold, interBold)
	return &canvas{pdf: pdf, glyphs: glyphs}, nil
}

func (c *canvas) page() {
	c.pdf.AddPage()
	c.bar(0, 0, pageWidth, pageHeight, white)
}

func (c *canvas) bar(x, y, w, h float64, fill rgb) {
	c.pdf.SetFillColor(fill.r, fill.g, fill.b)
	c.pdf.Rect(x, y, w, h, "F")
}

// outline draws an empty bar, with its line inside the given size.
func (c *canvas) outline(x, y, w, h float64) {
	line := min(hairline, w/2, h/2)
	c.pdf.SetDrawColor(black.r, black.g, black.b)
	c.pdf.SetLineWidth(line)
	c.pdf.Rect(x+line/2, y+line/2, w-line, h-line, "D")
}

// roundedTop draws a bar with its upper corners rounded.
func (c *canvas) roundedTop(x, y, w, h, radius float64, fill rgb) {
	c.pdf.SetFillColor(fill.r, fill.g, fill.b)
	c.pdf.RoundedRect(x, y, w, h, radius, "12", "F")
}

func (c *canvas) frame(x, y, w, h, radius float64) {
	c.pdf.SetDrawColor(blue.r, blue.g, blue.b)
	c.pdf.SetLineWidth(0.5)
	c.pdf.RoundedRect(x, y, w, h, radius, "1234", "D")
}

func (c *canvas) rule(x, y, w float64) { c.bar(x, y, w, hairline, black) }

// printable drops characters the font can't show, such as emoji.
func (c *canvas) printable(s string) string {
	s = strings.Map(func(r rune) rune {
		if i, err := c.glyphs.GlyphIndex(&c.buf, r); err != nil || i == 0 {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

type style struct {
	weight string
	size   float64
	color  rgb
	// align is L, C or R.
	align string
}

// text writes one line in a box of width w, shortened with an ellipsis if it doesn't fit.
func (c *canvas) text(x, y, w float64, s string, st style) {
	c.pdf.SetFont(font, st.weight, st.size)
	c.pdf.SetTextColor(st.color.r, st.color.g, st.color.b)
	s = c.printable(s)
	if c.pdf.GetStringWidth(s) > w {
		rs := []rune(s)
		for len(rs) > 0 && c.pdf.GetStringWidth(string(rs)+"…") > w {
			rs = rs[:len(rs)-1]
		}
		s = strings.TrimSpace(string(rs)) + "…"
	}
	c.pdf.SetXY(x, y)
	c.pdf.CellFormat(w, lineHeight(st.size), s, "", 0, st.align+"M", false, 0, "")
}

// fit returns the largest size up to largest at which s fits in w, or smallest if none does.
func (c *canvas) fit(s, weight string, w, largest, smallest float64) float64 {
	s = c.printable(s)
	for size := largest; size > smallest; size-- {
		c.pdf.SetFont(font, weight, size)
		if c.pdf.GetStringWidth(s) <= w {
			return size
		}
	}
	return smallest
}

// headline writes s as large as fits on one line, down to a minimum below which it is shortened.
func (c *canvas) headline(x, y, w float64, s string, largest float64) {
	size := c.fit(s, bold, w, largest, 28)
	// Anchored at the bottom, so the text below stays at the same distance.
	c.text(x, y+lineHeight(largest)-lineHeight(size), w, s, style{bold, size, blue, "L"})
}

// paragraph wraps s in a box of width w and returns the y below it.
func (c *canvas) paragraph(x, y, w float64, s string, st style) float64 {
	c.pdf.SetFont(font, st.weight, st.size)
	c.pdf.SetTextColor(st.color.r, st.color.g, st.color.b)
	c.pdf.SetXY(x, y)
	c.pdf.MultiCell(w, lineHeight(st.size), c.printable(s), "", st.align, false)
	return c.pdf.GetY()
}

// lineHeight in mm of a font size in points.
func lineHeight(size float64) float64 { return size * 0.3528 * 1.25 }
