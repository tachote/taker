package render

import (
	"image"
	"image/color"
	"strconv"
)

// Value links: a long value one step shows and a later step sends again
// (a token returned, then used) is underlined, dashed, wherever it is
// drawn, and the later step's pane says where it came from. The evidence
// says it in pixels, not only the narration: two long tokens look alike.

// ValueLink is one place a step draws a linked value.
type ValueLink struct {
	// Spans are the cells of the value, one rect per row it is drawn on
	// (step coordinates); Rows the Geo.Rows index of each.
	Spans []image.Rectangle
	Rows  []int
	// From is the stage (from 1) the value first shows in, on a later
	// step's link; 0 on the step that first shows it.
	From int
}

// FindText is where v is drawn: for each place, the cells it covers, one
// rect per row (a value wrapped over the rows of one line spans them), and
// those rows' indexes. A place with a cell under a redaction box is left
// out: the box and its tag already say it.
func (g *Geometry) FindText(v string) (spans [][]image.Rectangle, rows [][]int) {
	want := []rune(v)
	if len(want) == 0 {
		return nil, nil
	}
	type cell struct {
		row    int
		x0, x1 int
	}
	var line []rune
	var cells []cell
	flush := func() {
		for i := 0; i+len(want) <= len(line); i++ {
			if string(line[i:i+len(want)]) != v {
				continue
			}
			var sp []image.Rectangle
			var rs []int
			boxed := false
			for _, c := range cells[i : i+len(want)] {
				r := g.Rows[c.row]
				if g.underBox(image.Pt((c.x0+c.x1)/2, (r.Rect.Min.Y+r.Rect.Max.Y)/2)) {
					boxed = true
					break
				}
				if n := len(rs); n > 0 && rs[n-1] == c.row {
					sp[n-1].Max.X = c.x1
					continue
				}
				sp = append(sp, image.Rect(c.x0, r.Rect.Min.Y, c.x1, r.Rect.Max.Y))
				rs = append(rs, c.row)
			}
			if !boxed {
				spans, rows = append(spans, sp), append(rows, rs)
			}
			i += len(want) - 1
		}
		line, cells = line[:0], cells[:0]
	}
	for ri, r := range g.Rows {
		if r.Gap || !r.Continuation || (ri > 0 && g.Rows[ri-1].Panel != r.Panel) {
			flush()
		}
		if r.Gap {
			continue
		}
		x0 := r.TextX
		for k, c := range []rune(r.Text) {
			if k >= len(r.Stops) {
				break
			}
			line = append(line, c)
			cells = append(cells, cell{ri, x0, r.Stops[k]})
			x0 = r.Stops[k]
		}
	}
	flush()
	return spans, rows
}

// linkColour is the dashed underline's and the label's colour: a blue no
// mark, status or stage uses.
func linkColour(light bool) color.NRGBA {
	if light {
		return rgb(0x1f, 0x6f, 0xd1)
	}
	return rgb(0x58, 0xa6, 0xff)
}

// drawLinks underlines each linked value once its row has shown, and puts
// the source of a later step's value at the right of its pane's title band.
func (s *story) drawLinks(o overlay, st *storyStep, c contentState) {
	if len(st.Links) == 0 || st.Geo == nil {
		return
	}
	light := luminance(st.Theme.UI.TabBarBg) > 0.5
	col := linkColour(light)
	shown := func(row int) bool {
		if st.Animate == AnimNone {
			return true
		}
		for pos, i := range st.order {
			if i == row {
				return pos < c.done
			}
		}
		return false
	}
	labelled := map[int]bool{}
	for _, l := range st.Links {
		for k, r := range l.Spans {
			if !shown(l.Rows[k]) {
				continue
			}
			y := r.Max.Y - 3
			for x := r.Min.X; x < r.Max.X; x++ {
				if (x-r.Min.X)%6 < 4 {
					o.blend(x, y, col, 0.95)
					o.blend(x, y+1, col, 0.95)
				}
			}
		}
		if l.From == 0 || len(l.Rows) == 0 {
			continue
		}
		p := st.Geo.Rows[l.Rows[0]].Panel
		band := st.Geo.Panels[p].TitleBand
		if band.Empty() || labelled[p] {
			continue
		}
		labelled[p] = true
		s.drawLinkLabel(o, st, band, l.From, col)
	}
}

// linkLabel is what a later step's pane says of a linked value.
func linkLabel(lang string, from int) string {
	if lang == "es" {
		return "valor del paso " + strconv.Itoa(from)
	}
	return "value from step " + strconv.Itoa(from)
}

// drawLinkLabel draws the label right-aligned in band: a dashed swatch,
// as the value is underlined, then the words.
func (s *story) drawLinkLabel(o overlay, st *storyStep, band image.Rectangle, from int, col color.NRGBA) {
	f := s.fonts.chip
	text := linkLabel(st.Lang, from)
	sw := 18
	w := sw + 8 + f.width(text, false)
	x := band.Max.X - 14 - w
	if x < band.Min.X {
		return
	}
	base := f.baseline(band.Min.Y, band.Dy())
	for xx := x; xx < x+sw; xx++ {
		if (xx-x)%6 < 4 {
			o.blend(xx, base+1, col, 0.95)
			o.blend(xx, base+2, col, 0.95)
		}
	}
	f.draw(o, text, -1, x+sw+8, base, col, 1, false)
}
