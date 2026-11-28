package render

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"

	customfont "github.com/tachote/taker/font"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomedium"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// The story's own words — narration, callouts, cards, chips — are set in a
// proportional sans (Go Regular and Go Medium), so they read as the
// narrator's voice and not as more evidence. A character the Go fonts lack
// falls back to the evidence's monospace face.

// uiFont is one size of the story's sans.
type uiFont struct {
	reg, med, mono  font.Face
	ascent, descent int
	lineH           int
	boxW            int // width of a redaction box
}

var (
	goRegular = sync.OnceValues(func() (*opentype.Font, error) { return opentype.Parse(goregular.TTF) })
	goMedium  = sync.OnceValues(func() (*opentype.Font, error) { return opentype.Parse(gomedium.TTF) })
	uiFonts   sync.Map // float64 size → *uiFont
)

// uiFontFor loads the sans at sizePt (at the evidence's DPI).
func uiFontFor(sizePt float64) (*uiFont, error) {
	if f, ok := uiFonts.Load(sizePt); ok {
		return f.(*uiFont), nil
	}
	reg, err := goRegular()
	if err != nil {
		return nil, fmt.Errorf("parse Go Regular: %w", err)
	}
	med, err := goMedium()
	if err != nil {
		return nil, fmt.Errorf("parse Go Medium: %w", err)
	}
	opts := &opentype.FaceOptions{Size: sizePt, DPI: fontDPI, Hinting: font.HintingFull}
	rf, err := opentype.NewFace(reg, opts)
	if err != nil {
		return nil, err
	}
	mf, err := opentype.NewFace(med, opts)
	if err != nil {
		return nil, err
	}
	mono, err := customfont.LoadFace(sizePt*0.92, fontDPI)
	if err != nil {
		return nil, err
	}
	fm := rf.Metrics()
	a, d := fm.Ascent.Ceil(), fm.Descent.Ceil()
	f := &uiFont{reg: newCachedFace(rf), med: newCachedFace(mf), mono: newCachedFace(mono),
		ascent: a, descent: d, lineH: int(math.Round(float64(a+d) * 1.32))}
	f.boxW = 5 * f.runeW('0', false)
	uiFonts.Store(sizePt, f)
	return f, nil
}

// face is the face that draws r.
func (f *uiFont) face(r rune, medium bool) font.Face {
	p := f.reg
	if medium {
		p = f.med
	}
	// Go's hyphen is a wide minus: "2026-11-27" reads as en dashes. The
	// code font's hyphen is the short one people type.
	if r == '-' {
		return f.mono
	}
	if _, ok := p.GlyphAdvance(r); ok || r == ' ' {
		return p
	}
	return f.mono
}

func (f *uiFont) runeW(r rune, medium bool) int {
	if r == RedactRune {
		return f.boxW
	}
	if TagOf(r) > 0 {
		return 0
	}
	adv, _ := f.face(r, medium).GlyphAdvance(r)
	return adv.Round()
}

// width is how wide s is drawn. Glyphs advance by whole pixels and without
// kerning, so a line typed a character at a time never shifts.
func (f *uiFont) width(s string, medium bool) int {
	w := 0
	for _, r := range s {
		w += f.runeW(r, medium)
	}
	return w
}

// baseline centres the font's line box in a band of height h at y.
func (f *uiFont) baseline(y, h int) int { return y + (h-(f.ascent+f.descent))/2 + f.ascent }

// painter is a surface text and shapes are blended onto: the frame itself,
// or an overlay that records what it touched.
type painter interface {
	blend(x, y int, c color.NRGBA, a float64)
}

// imgPainter blends straight into an image.
type imgPainter struct{ img *image.NRGBA }

func (p imgPainter) blend(x, y int, c color.NRGBA, a float64) {
	if a <= 0 || !(image.Point{x, y}).In(p.img.Rect) {
		return
	}
	p.img.SetNRGBA(x, y, mix(p.img.NRGBAAt(x, y), c, clamp01(a)))
}

// draw draws the first n runes of s (all with n < 0) at x on baseline and
// returns the x after the last one. A RedactRune is a black box, or with a
// TagRune after it a tagged box (light or dark as the text is dark or
// light).
func (f *uiFont) draw(p painter, s string, n, x, base int, c color.NRGBA, alpha float64, medium bool) int {
	rs := []rune(s)
	for i, r := range rs {
		if n == 0 {
			break
		}
		n--
		if TagOf(r) > 0 {
			continue
		}
		if r == RedactRune {
			w := f.boxW
			box := image.Rect(x+1, base-f.ascent+3, x+w-2, base+f.descent-2)
			if i+1 < len(rs) && TagOf(rs[i+1]) > 0 {
				drawTagBox(p, box, TagName(TagOf(rs[i+1])), luminance(c) < 0.5, f, alpha)
			} else {
				for y := box.Min.Y; y < box.Max.Y; y++ {
					for xx := box.Min.X; xx < box.Max.X; xx++ {
						p.blend(xx, y, color.NRGBA{0, 0, 0, 0xff}, alpha)
					}
				}
			}
			x += w
			continue
		}
		face := f.face(r, medium)
		dr, mask, mp, adv, _ := face.Glyph(fixed.P(x, base), r)
		if am, ok := mask.(*image.Alpha); ok && !dr.Empty() {
			for yy := 0; yy < dr.Dy(); yy++ {
				for xx := 0; xx < dr.Dx(); xx++ {
					if a := am.Pix[(mp.Y+yy)*am.Stride+mp.X+xx]; a > 0 {
						p.blend(dr.Min.X+xx, dr.Min.Y+yy, c, float64(a)/255*alpha)
					}
				}
			}
		}
		x += adv.Round()
	}
	return x
}

// wrapBy fills lines no wider than max, breaking at spaces; a word longer
// than a line is cut. "\n" forces a break. w measures a string and space is
// the width of the gap between words.
func wrapBy(text string, max int, w func(string) int, space int) []string {
	var out []string
	for _, para := range strings.Split(text, "\n") {
		line, n := "", 0
		for _, word := range strings.Fields(para) {
			wc := w(word)
			for wc > max {
				// Cut the word where it stops fitting.
				if n > 0 {
					out = append(out, line)
					line, n = "", 0
				}
				head, cells := "", 0
				for _, r := range word {
					c := w(string(r))
					if cells+c > max {
						break
					}
					head += string(r)
					cells += c
				}
				if head == "" { // a box wider than the line: keep it whole
					head = string([]rune(word)[0])
				}
				out = append(out, head)
				word = word[len(head):]
				wc = w(word)
			}
			if word == "" {
				continue
			}
			switch {
			case n == 0:
				line, n = word, wc
			case n+space+wc <= max:
				line += " " + word
				n += space + wc
			default:
				out = append(out, line)
				line, n = word, wc
			}
		}
		out = append(out, line)
	}
	return out
}

// strongText is the narration's ink on bg: near white on a dark card, near
// black on a light one.
func strongText(bg color.NRGBA) color.NRGBA {
	if luminance(bg) < 0.35 {
		return rgb(0xf0, 0xf1, 0xf3)
	}
	return rgb(0x1b, 0x1f, 0x24)
}

// pill fills a rounded rectangle with fill and strokes its edge.
func pill(p painter, r image.Rectangle, rad float64, fill, edge color.NRGBA, fillA, edgeA, edgeW float64) {
	x0, y0, x1, y1 := float64(r.Min.X), float64(r.Min.Y), float64(r.Max.X), float64(r.Max.Y)
	for y := r.Min.Y - 2; y <= r.Max.Y+1; y++ {
		for x := r.Min.X - 2; x <= r.Max.X+1; x++ {
			d := roundRectDist(float64(x)+0.5, float64(y)+0.5, x0, y0, x1, y1, rad)
			if cov := clamp01(0.5 - d); cov > 0 && fillA > 0 {
				p.blend(x, y, fill, cov*fillA)
			}
			if edgeA > 0 {
				if cov := clamp01(edgeW/2 + 0.5 - math.Abs(d+edgeW/2)); cov > 0 {
					p.blend(x, y, edge, cov*edgeA)
				}
			}
		}
	}
}

// disk fills a circle.
func disk(p painter, cx, cy, r float64, c color.NRGBA, alpha float64) {
	for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
		for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			if cov := clamp01(r - d + 0.5); cov > 0 {
				p.blend(x, y, c, cov*alpha)
			}
		}
	}
}

// sansFace is one weight of a uiFont as a font.Face: the story's sans with
// its monospace fallback, for code that draws through a face (the band).
type sansFace struct {
	f      *uiFont
	medium bool
}

func (s sansFace) Close() error { return nil }

func (s sansFace) Glyph(dot fixed.Point26_6, r rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	return s.f.face(r, s.medium).Glyph(dot, r)
}

func (s sansFace) GlyphBounds(r rune) (fixed.Rectangle26_6, fixed.Int26_6, bool) {
	return s.f.face(r, s.medium).GlyphBounds(r)
}

func (s sansFace) GlyphAdvance(r rune) (fixed.Int26_6, bool) {
	return s.f.face(r, s.medium).GlyphAdvance(r)
}

func (s sansFace) Kern(r0, r1 rune) fixed.Int26_6 { return 0 }

func (s sansFace) Metrics() font.Metrics {
	if s.medium {
		return s.f.med.Metrics()
	}
	return s.f.reg.Metrics()
}
