package render

import (
	"image"
	"image/color"
	"math"
	"strconv"

	"golang.org/x/image/draw"
)

// The climax: a flow with an outro verdict ends its last step on its last
// beat's effect, held at its peak until the outro. At the peak the band's
// last node and the progress bar turn danger red and the verdict shows as
// a chip beside the marks — in free space only, by the callouts' rule —
// scaling in with one ripple. The crossfade to the outro carries the chip
// to the verdict's place on the card, where it has landed.

const (
	climaxScaleMS = 180.0 // the chip scales from climaxScale0 to 1
	climaxScale0  = 0.92
	climaxGapMin  = 16  // between the chip and the marks it sits beside
	climaxGapMax  = 220 // past this the chip no longer reads as theirs
	spriteMargin  = 3   // a sprite's room for the pill's soft edge
)

// climaxPlan is the climax of the last step: the beat it holds, and where
// its verdict chip goes in that beat's peak view (area coordinates, the
// sprite's top-left); found is false when no free room fits the chip.
type climaxPlan struct {
	beat   int
	at     image.Point
	found  bool
	sprite *image.RGBA
}

// danger is the red of the climax and the verdict.
func (s *story) danger() color.NRGBA {
	if luminance(s.ui.ChromeBg) > 0.4 {
		return rgb(0xce, 0x2c, 0x31)
	}
	return rgb(0xe5, 0x48, 0x4d)
}

// planClimax finds the climax of the last step, when the flow has an outro
// verdict and the step's last beat points at the evidence.
func (s *story) planClimax() *climaxPlan {
	if s.cfg.Outro == nil || s.cfg.Outro.Verdict == "" || s.cards == nil {
		return nil
	}
	st := s.steps[len(s.steps)-1]
	b := len(st.Beats) - 1
	if b < 0 || st.region(b).Empty() {
		return nil
	}
	fx := st.fx(b)
	if !fx.Zoom && !fx.Focus && !fx.Callout && fx.Pin == 0 {
		return nil
	}
	c := &climaxPlan{beat: b, sprite: s.verdictSprite(s.cfg.Outro.Verdict)}
	c.at, c.found = s.placeChip(st, b, c.sprite.Rect.Size())
	return c
}

// isClimax says whether beat b of st is the held climax.
func (s *story) isClimax(st *storyStep, b int) bool {
	return s.climax != nil && st.idx == len(s.steps)-1 && b == s.climax.beat
}

// climaxPeak is when, in step time, the climax beat's effects are all the
// way in: the chip and the red come then.
func (s *story) climaxPeak(st *storyStep, b int) float64 {
	from, to := st.beatSpan(b)
	eff := func(ms float64) float64 { return math.Min(ms/s.speed, to-from) }
	peak := eff(spotMS)
	if st.fx(b).Zoom {
		peak = math.Max(peak, eff(zoomMS))
	}
	return from + peak
}

// placeChip finds the free rectangle of size sz nearest beat b's marks in
// its peak view, clear of glyphs, boxes, marks, badges and the beat's own
// callout.
func (s *story) placeChip(st *storyStep, b int, sz image.Point) (image.Point, bool) {
	v := s.peakView(st, b)
	occ := s.occupancy(st, v)
	reg := v.rect(st.region(b).Add(image.Pt(st.ox, 0)))
	for _, j := range st.beatBadges(b) {
		reg = reg.Union(st.badgeRect(j, v))
	}
	var callout image.Rectangle
	if pl, ok := st.callouts[b]; ok {
		callout = pl.rect.Inset(-2 * calloutClear)
	}
	best, bestScore := image.Point{}, math.Inf(1)
	for y := 0; y+sz.Y <= s.lay.ContentH; y += calloutStep {
		for x := 0; x+sz.X <= s.lay.Width; x += calloutStep {
			r := image.Rect(x, y, x+sz.X, y+sz.Y)
			dx := max(reg.Min.X-r.Max.X, r.Min.X-reg.Max.X, 0)
			dy := max(reg.Min.Y-r.Max.Y, r.Min.Y-reg.Max.Y, 0)
			gap := math.Hypot(float64(dx), float64(dy))
			if gap < climaxGapMin || gap > climaxGapMax || r.Overlaps(callout) || !occ.free(r.Inset(-calloutClear)) {
				continue
			}
			// Nearest first; between equals, beside the marks' rows
			// before above or below them.
			score := gap
			if dy > 0 {
				score += 24
			}
			if score < bestScore {
				best, bestScore = r.Min, score
			}
		}
	}
	return best, !math.IsInf(bestScore, 1)
}

// verdictSprite is the verdict chip on a clear canvas: the red pill and
// its text, drawn once and composited wherever the chip goes.
func (s *story) verdictSprite(text string) *image.RGBA {
	f := s.cards.chip
	ch := f.lineH + 16
	cw := f.width(text, true) + 40
	m := spriteMargin
	img := image.NewRGBA(image.Rect(0, 0, cw+2*m, ch+2*m))
	p := spritePainter{img}
	red := s.danger()
	pill(p, image.Rect(m, m, m+cw, m+ch), float64(ch)/2, mix(s.ui.ChromeBg, red, 0.2), red, 1, 1, 1.5)
	f.draw(p, text, -1, m+20, f.baseline(m, ch), strongText(s.ui.ChromeBg), 1, true)
	return img
}

// spriteRect is the pill's own rectangle for a sprite drawn at at.
func spriteRect(spr *image.RGBA, at image.Point) image.Rectangle {
	return image.Rectangle{Min: at, Max: at.Add(spr.Rect.Size())}.Inset(spriteMargin)
}

// spritePainter paints onto a clear premultiplied canvas.
type spritePainter struct{ img *image.RGBA }

func (p spritePainter) blend(x, y int, c color.NRGBA, a float64) {
	if a <= 0 || !(image.Point{x, y}).In(p.img.Rect) {
		return
	}
	a = clamp01(a * float64(c.A) / 255)
	d := p.img.Pix[p.img.PixOffset(x, y):]
	for k, v := range [3]uint8{c.R, c.G, c.B} {
		d[k] = uint8(math.Round(float64(v)*a + float64(d[k])*(1-a)))
	}
	d[3] = uint8(math.Round(255*a + float64(d[3])*(1-a)))
}

// drawSprite composites spr with its top-left at at, scaled by k about its
// centre, at opacity alpha.
func drawSprite(p painter, spr *image.RGBA, at image.Point, k, alpha float64) {
	src := spr
	if k != 1 {
		w := max(1, int(math.Round(float64(spr.Rect.Dx())*k)))
		h := max(1, int(math.Round(float64(spr.Rect.Dy())*k)))
		src = image.NewRGBA(image.Rect(0, 0, w, h))
		draw.CatmullRom.Scale(src, src.Rect, spr, spr.Rect, draw.Src, nil)
		at = at.Add(image.Pt((spr.Rect.Dx()-w)/2, (spr.Rect.Dy()-h)/2))
	}
	for y := 0; y < src.Rect.Dy(); y++ {
		for x := 0; x < src.Rect.Dx(); x++ {
			d := src.Pix[src.PixOffset(x, y):]
			if d[3] == 0 {
				continue
			}
			un := func(v uint8) uint8 { return uint8(min(255, int(v)*255/int(d[3]))) }
			p.blend(at.X+x, at.Y+y, color.NRGBA{un(d[0]), un(d[1]), un(d[2]), 0xff}, alpha*float64(d[3])/255)
		}
	}
}

// climaxIn is how far the chip and the red are in at hot fraction k.
func climaxIn(k float64) float64 { return easeOut(clamp01(k * rippleMS / climaxScaleMS)) }

// drawClimaxBand turns the band's last node and the progress bar (prog px
// long) red, k of the way through the climax's entrance (0..1).
func (s *story) drawClimaxBand(img *image.NRGBA, st *storyStep, k float64, prog int) {
	red, ks := s.danger(), climaxIn(k)
	s.f.drawHotNode(img, s.lastStage(st.idx), red, ks)
	fillRect(img, image.Rect(0, flowBandH-flowTrackH, prog, flowBandH), mix(s.f.pal.accent, red, ks))
}

// drawClimaxChip is the verdict chip scaling in beside the marks, with its
// ripple, k of the way through the entrance. o paints the frame.
func (s *story) drawClimaxChip(o overlay, k float64) {
	if !s.climax.found {
		return
	}
	red, ks := s.danger(), climaxIn(k)
	at := s.climax.at.Add(image.Pt(0, flowBandH))
	drawSprite(o, s.climax.sprite, at, climaxScale0+(1-climaxScale0)*ks, ks)
	if k < 1 {
		r := spriteRect(s.climax.sprite, at)
		grow := 2 + 10*easeOut(k)
		ringRect(o, r, grow, 2.2, float64(r.Dy())/2+grow, red, 0.9*math.Pow(1-k, 1.4))
	}
}

// drawHotNode turns band node j the colour c, at opacity a: its halo, its
// disc and its number.
func (f *flow) drawHotNode(img *image.NRGBA, j int, c color.NRGBA, a float64) {
	if j < 0 || j >= len(f.band.cx) || a <= 0 {
		return
	}
	cx, cy := float64(f.band.cx[j]), float64(f.band.cy)
	fillDisk(img, cx, cy, flowHaloR, c, 0.22*a)
	fillDisk(img, cx, cy, flowCircleR, c, a)
	num := strconv.Itoa(j + 1)
	tw := textWidth(f.m.uiFace, num)
	top := f.band.cy - flowCircleR
	drawString(img, f.m.uiFace, num, f.band.cx[j]-tw/2, f.m.baselineUI(top, 2*flowCircleR), withAlpha(rgb(0xff, 0xff, 0xff), a))
}
