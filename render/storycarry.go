package render

import (
	"image"
	"math"
)

// A value a step got back and the next step sends carries over between
// them: the tagged box that hides it in the first step lifts off, flies to
// where the next step will send it, and waits there until that row is
// written around it. The box is the redaction's own (opaque, the value's
// tag on it): no secret moves, only where it is shown.

// carry is the box that flies into a step: from the step before (step
// coordinates there), to this step (step coordinates here).
type carry struct {
	from, to image.Rectangle
	tag      string
}

// carryMS is a transition that carries a box: longer than a fade, so the
// flight reads.
const carryMS = 680.0

// findCarry is the box that flies from step a into step b: the first tag
// b's boxes carry that a's carry too, from a's first box with it to b's.
// It is nil when the steps share no tag.
func findCarry(a, b *storyStep) *carry {
	for _, tb := range b.Tags {
		for _, ta := range a.Tags {
			if ta.Tag != "" && ta.Tag == tb.Tag {
				return &carry{from: ta.Rect, to: tb.Rect, tag: tb.Tag}
			}
		}
	}
	return nil
}

// drawCarry draws the flying box u (0..1) of the way through the
// transition from step a into step b, onto the frame fr.
func (s *story) drawCarry(fr *image.NRGBA, a, b *storyStep, u float64) {
	c := b.carry
	src := c.from.Add(a.off()).Add(image.Pt(0, flowBandH))
	dst := c.to.Add(b.off()).Add(image.Pt(0, flowBandH))
	e := easeInOut(u)
	// Along an arc above the straight line, a little larger mid-flight:
	// lifted off the page, set down again.
	lerp := func(p, q int) float64 { return float64(p) + (float64(q)-float64(p))*e }
	w, h := lerp(src.Dx(), dst.Dx()), lerp(src.Dy(), dst.Dy())
	cx := lerp((src.Min.X+src.Max.X)/2, (dst.Min.X+dst.Max.X)/2)
	cy := lerp((src.Min.Y+src.Max.Y)/2, (dst.Min.Y+dst.Max.Y)/2) - carryArc*4*e*(1-e)
	lift := 4 * e * (1 - e)
	sc := 1 + 0.08*lift
	w, h = w*sc, h*sc
	r := image.Rect(int(math.Round(cx-w/2)), int(math.Round(cy-h/2)), int(math.Round(cx+w/2)), int(math.Round(cy+h/2)))
	o := overlay{img: fr}
	// A soft shadow, further below the higher the box is.
	sh := r.Add(image.Pt(0, int(math.Round(2+8*lift))))
	const blur = 10.0
	for y := sh.Min.Y - int(blur); y < sh.Max.Y+int(blur); y++ {
		for x := sh.Min.X - int(blur); x < sh.Max.X+int(blur); x++ {
			d := roundRectDist(float64(x)+0.5, float64(y)+0.5, float64(sh.Min.X), float64(sh.Min.Y), float64(sh.Max.X), float64(sh.Max.Y), 4)
			if k := clamp01(1 - d/blur); k > 0 {
				o.blend(x, y, rgb(0, 0, 0), (0.18+0.22*lift)*k*k)
			}
		}
	}
	drawTagBox(o, r, c.tag, b.tagLight(c.to), s.fonts.chip, 1)
	ringRect(o, r, 2, 2, 3, s.ui.TabAccent, 0.9)
}

// carryArc is how far above the straight line the flight's arc rises.
const carryArc = 70.0
