package render

import (
	"image"
	"image/color"
	"strconv"
)

// Redaction tags: a flow names each hidden value S1, S2... by the order it
// first appears in, and every box that hides it, in the evidence and in the
// narration, carries the name. The box is still opaque: a grey fill with a
// faint 45° hatch, drawn over the black box of the render, never smaller.

// BoxTag is a redaction box of a step's evidence (step coordinates, as
// Geometry.Redactions records it) and the tag of the value it hides.
type BoxTag struct {
	Rect image.Rectangle
	Tag  string
}

// tagRune0 is the first of the runes that follow a RedactRune in
// narration to name its value: tagRune0+k is tag Sk. They draw nothing.
const tagRune0 = rune(0xE100)

// MaxTags is how many values a flow can name.
const MaxTags = 0xFF

// TagRune is the rune that names tag Sk after a RedactRune (k from 1).
func TagRune(k int) rune { return tagRune0 + rune(k) }

// TagOf is the k of a tag rune, or 0 for any other rune.
func TagOf(r rune) int {
	if r > tagRune0 && r <= tagRune0+MaxTags {
		return int(r - tagRune0)
	}
	return 0
}

// TagName is "S1" for k 1.
func TagName(k int) string { return "S" + strconv.Itoa(k) }

const (
	tagHatchPeriod = 8    // px between the hatch's lines
	tagHatchW      = 2    // px of each line
	tagHatchA      = 0.15 // the hatch's opacity over the fill
	tagEdgeA       = 0.22 // the 1px edge that keeps the box's shape
)

// tagColors are a tagged box's fill, hatch and text on a light or a dark
// surface.
func tagColors(light bool) (fill, hatch, text color.NRGBA) {
	if light {
		return rgb(0xd0, 0xd0, 0xd0), rgb(0, 0, 0), rgb(0x33, 0x33, 0x33)
	}
	return rgb(0x2b, 0x2b, 0x2b), rgb(0xff, 0xff, 0xff), rgb(0xc8, 0xc8, 0xc8)
}

// drawTagBox paints a tagged box over r: the fill and its hatch to every
// edge, and the tag centred when it fits.
func drawTagBox(p painter, r image.Rectangle, tag string, light bool, f *uiFont, alpha float64) {
	fill, hatch, text := tagColors(light)
	shade := mix(fill, hatch, tagHatchA)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c := fill
			switch {
			case x == r.Min.X || x == r.Max.X-1 || y == r.Min.Y || y == r.Max.Y-1:
				c = mix(fill, hatch, tagEdgeA)
			case (x+y)%tagHatchPeriod < tagHatchW:
				c = shade
			}
			p.blend(x, y, c, alpha)
		}
	}
	if tag == "" || f == nil {
		return
	}
	tw := f.width(tag, true)
	if tw+6 > r.Dx() || f.ascent+f.descent > r.Dy()+8 {
		return
	}
	f.draw(clipPainter{p, r}, tag, -1, r.Min.X+(r.Dx()-tw)/2, f.baseline(r.Min.Y, r.Dy()), text, alpha, true)
}

// clipPainter keeps a painter inside r.
type clipPainter struct {
	p painter
	r image.Rectangle
}

func (c clipPainter) blend(x, y int, col color.NRGBA, a float64) {
	if (image.Point{x, y}).In(c.r) {
		c.p.blend(x, y, col, a)
	}
}

// tagLight says whether box r of st sits on a light surface: the pane's
// colour beside it, from the render without boxes.
func (st *storyStep) tagLight(r image.Rectangle) bool {
	src := st.Blank
	if src == nil {
		src = st.NoMarks
	}
	if src == nil {
		src = st.Final
	}
	p := image.Pt(max(r.Min.X-2, 0), (r.Min.Y+r.Max.Y)/2)
	if !p.In(src.Rect) {
		return false
	}
	return luminance(src.NRGBAAt(p.X, p.Y)) > 0.5
}

// drawTags paints the tagged boxes over the evidence in state c, each as
// far as its row is shown: a row not reached yet shows no box, a row being
// typed shows the part of it typed.
func (s *story) drawTags(o overlay, st *storyStep, c contentState) {
	if len(st.Tags) == 0 {
		return
	}
	for _, t := range st.Tags {
		r := t.Rect
		// The box that flew in waits at its place, ringed, until its row
		// is written all the way around it.
		if cr := st.carry; cr != nil && t.Rect == cr.to && st.Animate != AnimNone && !st.rowDone(r, c) {
			drawTagBox(o, r, t.Tag, st.tagLight(r), s.fonts.chip, 1)
			ringRect(o, r, 2, 2, 3, s.ui.TabAccent, 0.9)
			continue
		}
		if st.Animate != AnimNone && st.Geo != nil {
			shown := false
			mid := image.Pt(r.Min.X, (r.Min.Y+r.Max.Y)/2)
			for pos, i := range st.order {
				row := st.Geo.Rows[i]
				if !mid.In(row.Rect) {
					continue
				}
				switch {
				case pos < c.done:
					shown = true
				case pos == c.done && c.partial > 0:
					k := min(c.partial, row.Cells())
					x1 := row.TextX
					if k > 0 {
						x1 = row.Stops[k-1]
					}
					r.Max.X = min(r.Max.X, x1)
					shown = !r.Empty()
				}
				break
			}
			if !shown {
				continue
			}
		}
		drawTagBox(clipPainter{o, r}, t.Rect, t.Tag, st.tagLight(t.Rect), s.fonts.chip, 1)
	}
}

// rowDone says whether the row box r sits in is all shown in state c.
func (st *storyStep) rowDone(r image.Rectangle, c contentState) bool {
	if st.Geo == nil {
		return true
	}
	mid := image.Pt(r.Min.X, (r.Min.Y+r.Max.Y)/2)
	for pos, i := range st.order {
		if mid.In(st.Geo.Rows[i].Rect) {
			return pos < c.done
		}
	}
	return true
}
