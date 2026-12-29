package recappdf

import (
	"strings"

	"codeberg.org/go-pdf/fpdf"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
)

// Pages are 16:9 slides, in millimetres.
const (
	pageWidth  = 320.0
	pageHeight = 180.0
	margin     = 20.0

	regular = ""
	bold    = "B"
	font    = "Go"
)

type rgb struct{ r, g, b int }

var white = rgb{255, 255, 255}

// theme colours a page: text is white, accent marks figures and bars, muted is for secondary text.
type theme struct{ background, accent, muted rgb }

var (
	themeCover    = theme{rgb{30, 27, 75}, rgb{250, 204, 21}, rgb{199, 196, 240}}
	themeItems    = theme{rgb{6, 78, 59}, rgb{110, 231, 183}, rgb{187, 222, 209}}
	themeUsed     = theme{rgb{124, 45, 18}, rgb{253, 186, 116}, rgb{243, 208, 188}}
	themeSpend    = theme{rgb{88, 28, 135}, rgb{240, 171, 252}, rgb{221, 199, 240}}
	themeCategory = theme{rgb{12, 74, 110}, rgb{125, 211, 252}, rgb{190, 217, 234}}
	themeMonths   = theme{rgb{30, 41, 59}, rgb{94, 234, 212}, rgb{190, 200, 214}}
	themeTrends   = theme{rgb{131, 24, 67}, rgb{249, 168, 212}, rgb{240, 196, 216}}
)

// canvas draws text and shapes on slides. fpdf keeps the first error and ignores later calls, so
// errors are only checked on output.
type canvas struct {
	pdf    *fpdf.Fpdf
	glyphs *sfnt.Font
	buf    sfnt.Buffer
	theme  theme
}

func newCanvas() (*canvas, error) {
	glyphs, err := sfnt.Parse(goregular.TTF)
	if err != nil {
		return nil, err
	}
	pdf := fpdf.NewCustom(&fpdf.InitType{UnitStr: "mm", Size: fpdf.SizeType{Wd: pageWidth, Ht: pageHeight}})
	pdf.SetMargins(0, 0, 0)
	pdf.SetCellMargin(0)
	pdf.SetAutoPageBreak(false, 0)
	pdf.AddUTF8FontFromBytes(font, regular, goregular.TTF)
	pdf.AddUTF8FontFromBytes(font, bold, gobold.TTF)
	return &canvas{pdf: pdf, glyphs: glyphs}, nil
}

func (c *canvas) page(t theme) {
	c.theme = t
	c.pdf.AddPage()
	c.rect(0, 0, pageWidth, pageHeight, 0, t.background)
}

func (c *canvas) rect(x, y, w, h, radius float64, fill rgb) {
	c.pdf.SetFillColor(fill.r, fill.g, fill.b)
	if radius = min(radius, w/2, h/2); radius > 0 {
		c.pdf.RoundedRect(x, y, w, h, radius, "1234", "F")
		return
	}
	c.pdf.Rect(x, y, w, h, "F")
}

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

// headline writes s as large as fits on one line, down to a minimum below which it is shortened.
func (c *canvas) headline(x, y, w float64, s string, largest float64) {
	size := largest
	for ; size > 28; size -= 2 {
		c.pdf.SetFont(font, bold, size)
		if c.pdf.GetStringWidth(c.printable(s)) <= w {
			break
		}
	}
	// Anchored at the bottom, so the text below stays at the same distance.
	c.text(x, y+lineHeight(largest)-lineHeight(size), w, s, style{bold, size, c.theme.accent, "L"})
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
