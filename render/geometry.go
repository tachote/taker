package render

import (
	"image"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/font"
)

// Variant selects which layers of a render are drawn. Every variant of one
// config has the same size and layout: they differ only inside the rows, so
// an animation can show a row as it will look (Final), before its marks pop
// (NoMarks), or before it arrives (Blank) by copying pixels between them —
// and never has to draw text of its own.
type Variant int

const (
	// VariantFinal is the image the normal commands write.
	VariantFinal Variant = iota
	// VariantNoMarks leaves out the mark washes and borders and the
	// marked-line number colour. Redaction boxes are still drawn.
	VariantNoMarks
	// VariantBlank leaves every row empty: no numbers, text, gap bands,
	// marks or redaction boxes. Header, gutter rule, footnote and caption
	// are drawn, so the frame around the rows is already final.
	VariantBlank
)

// Geometry describes where a render put its rows, panels and marks, in the
// output image's coordinates. It is filled when a Config or HTTPConfig
// carries one; the image itself is the same either way.
type Geometry struct {
	Rows   []RowGeom
	Panels []PanelGeom
	// Marks are the mark borders drawn (one per merged run), or the washes
	// when a line only has a wash.
	Marks  []MarkGeom
	Gutter image.Rectangle // line-number gutter of the first panel (empty for a transcript)
	// Redactions are the black boxes drawn over secrets, merged as drawn.
	Redactions []image.Rectangle
	// Window is the code or terminal window on the canvas (empty for HTTP
	// panes, which have none); Shadow says the render cast its own shadow.
	Window image.Rectangle
	Shadow bool
}

// RowGeom is one displayed row.
type RowGeom struct {
	Rect  image.Rectangle // the row's band across its panel
	TextX int             // x of the first character cell
	CellW int             // nominal cell width
	// Stops[i] is the x just past character i, measured with the face's
	// real advances, so a reveal of k characters clips at Stops[k-1].
	Stops []int
	// Ink[i] says character i draws something: not a space. With Stops it
	// tells the text from the free cells around it.
	Ink []bool
	// Text is what the row draws, one rune per stop: the redaction
	// self-check finds the secrets in it again and asks whether each one
	// lies under a box.
	Text  string
	Panel int // index into Geometry.Panels
	Line  int // source line number (0 for a gap band)
	Gap   bool
	// Continuation marks the second and later rows of a wrapped line.
	Continuation bool
}

// Cells is how many characters the row shows.
func (r RowGeom) Cells() int { return len(r.Stops) }

// PanelGeom is one editor pane: the snap's tab, or an HTTP side.
type PanelGeom struct {
	Name      string
	Title     string          // the title as drawn: Name, or its translation
	Rect      image.Rectangle // the whole pane, header included
	TitleBand image.Rectangle // HTTP: the band holding the pane title
	Body      image.Rectangle // below the header
}

// MarkGeom is one drawn mark box.
type MarkGeom struct {
	Rect  image.Rectangle
	Panel int
	// Line is a highlight of whole lines (hr, hs, hl naming no columns):
	// context for the reader, not a finding a beat points at.
	Line bool
}

// Pinnable is the index in Marks of each mark a beat can point at, in
// order: every mark but the whole-line highlights.
func (g *Geometry) Pinnable() []int {
	var out []int
	for i, m := range g.Marks {
		if !m.Line {
			out = append(out, i)
		}
	}
	return out
}

// MarkText is what mark i covers, as drawn: the characters whose cells
// it spans, rows of one wrapped line joined, other rows by a space, and
// each character under a redaction box as RedactRune (a run of them is one
// box). Line is the source line of its first row.
func (g *Geometry) MarkText(i int) (text string, line int) {
	if i < 0 || i >= len(g.Marks) {
		return "", 0
	}
	m := g.Marks[i]
	var b strings.Builder
	boxed := false
	for _, r := range g.Rows {
		mid := (r.Rect.Min.Y + r.Rect.Max.Y) / 2
		if r.Panel != m.Panel || r.Gap || mid < m.Rect.Min.Y || mid >= m.Rect.Max.Y {
			continue
		}
		if !r.Continuation {
			boxed = false // a box on another line is another box
		}
		var row []rune
		x0 := r.TextX
		for k, c := range []rune(r.Text) {
			if k >= len(r.Stops) {
				break
			}
			cx := (x0 + r.Stops[k]) / 2
			x0 = r.Stops[k]
			if cx < m.Rect.Min.X || cx >= m.Rect.Max.X {
				continue
			}
			if g.underBox(image.Pt(cx, mid)) {
				if !boxed {
					row = append(row, RedactRune)
				}
				boxed = true
				continue
			}
			boxed = false
			row = append(row, c)
		}
		if len(row) == 0 {
			continue
		}
		if b.Len() == 0 {
			line = r.Line
		} else if !r.Continuation {
			b.WriteByte(' ')
		}
		b.WriteString(string(row))
	}
	return strings.TrimSpace(b.String()), line
}

func (g *Geometry) underBox(p image.Point) bool {
	for _, r := range g.Redactions {
		if p.In(r) {
			return true
		}
	}
	return false
}

// MarkLetter names the i-th mark of a flow, from 0: A to Z, then AA, AB...
func MarkLetter(i int) string {
	if i < 26 {
		return string(rune('A' + i))
	}
	return MarkLetter(i/26-1) + string(rune('A'+i%26))
}

// MarkIndex is the inverse of MarkLetter, -1 for a string that is not one.
func MarkIndex(s string) int {
	if s == "" || len(s) > 3 {
		return -1
	}
	n := 0
	for _, r := range s {
		if r < 'A' || r > 'Z' {
			return -1
		}
		n = n*26 + int(r-'A') + 1
	}
	return n - 1
}

// translate moves every rectangle recorded from firstRow / firstPanel /
// firstMark on by d, and tags them with panel index p when p >= 0.
func (g *Geometry) translate(firstRow, firstPanel, firstMark, firstRedact int, d image.Point, p int) {
	for i := firstRow; i < len(g.Rows); i++ {
		r := &g.Rows[i]
		r.Rect = r.Rect.Add(d)
		r.TextX += d.X
		for k := range r.Stops {
			r.Stops[k] += d.X
		}
		if p >= 0 {
			r.Panel = p
		}
	}
	for i := firstPanel; i < len(g.Panels); i++ {
		pg := &g.Panels[i]
		pg.Rect = pg.Rect.Add(d)
		if !pg.TitleBand.Empty() {
			pg.TitleBand = pg.TitleBand.Add(d)
		}
		pg.Body = pg.Body.Add(d)
	}
	for i := firstRedact; i < len(g.Redactions); i++ {
		g.Redactions[i] = g.Redactions[i].Add(d)
	}
	for i := firstMark; i < len(g.Marks); i++ {
		g.Marks[i].Rect = g.Marks[i].Rect.Add(d)
		if p >= 0 {
			g.Marks[i].Panel = p
		}
	}
}

// stops measures where each character of a row ends, from x, which
// characters draw ink, and the row's text.
func stops(face font.Face, vl visualLine, x int) ([]int, []bool, string) {
	var out []int
	var ink []bool
	var text strings.Builder
	for _, tok := range vl.tokens {
		text.WriteString(tok.Text)
		for i, r := range tok.Text {
			out = append(out, x+textWidth(face, tok.Text[:i+utf8.RuneLen(r)]))
			ink = append(ink, !unicode.IsSpace(r))
		}
		x += textWidth(face, tok.Text)
	}
	return out, ink, text.String()
}

// Cell is the box of character i of the row.
func (r RowGeom) Cell(i int) image.Rectangle {
	x0 := r.TextX
	if i > 0 {
		x0 = r.Stops[i-1]
	}
	return image.Rect(x0, r.Rect.Min.Y, r.Stops[i], r.Rect.Max.Y)
}
