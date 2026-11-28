package render

import (
	"image"
	"image/color"
	"math"
	"strconv"
)

// The climax: a flow with an outro verdict ends its last step on its last
// beat's effect. At its peak the band's last node and the progress bar turn
// danger red, and stay red to the outro, while the view eases back to the
// whole step, settled, before the crossfade. The verdict itself is never drawn
// over the evidence: it is said on the outro card alone, once the recap's
// rows are in.

const (
	climaxScaleMS = 180.0 // the red comes in over this
	spriteMargin  = 3     // a sprite's room for the pill's soft edge
)

// climaxPlan is the climax of the last step: the beat it turns red on.
type climaxPlan struct {
	beat int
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
	return &climaxPlan{beat: b}
}

// isClimax says whether beat b of st is the climax.
func (s *story) isClimax(st *storyStep, b int) bool {
	return s.climax != nil && st.idx == len(s.steps)-1 && b == s.climax.beat
}

// climaxPeak is when, in step time, the climax beat's effects are all the
// way in: the red comes then.
func (s *story) climaxPeak(st *storyStep, b int) float64 {
	from, to := st.beatSpan(b)
	end := to - s.settleMS(st, b)
	eff := func(ms float64) float64 { return math.Min(ms/s.speed, (end-from)/2) }
	peak := eff(spotMS)
	if st.fx(b).Zoom {
		peak = math.Max(peak, eff(zoomMS))
	}
	return from + peak
}

// verdictSprite is the outro's verdict on a clear canvas: a block the
// card's width, tinted red with a solid red stripe at its left, the text
// a size above the recap rows. It is what the recap adds up to.
func (s *story) verdictSprite(text string) *image.RGBA {
	f := s.cards.verdict
	ch := s.verdictH()
	cw := s.cardW()
	m := spriteMargin
	img := image.NewRGBA(image.Rect(0, 0, cw+2*m, ch+2*m))
	p := spritePainter{img}
	red := s.danger()
	fill := mix(s.ui.ChromeBg, red, 0.16)
	x0, y0, x1, y1 := float64(m), float64(m), float64(m+cw), float64(m+ch)
	for y := m - 1; y <= m+ch; y++ {
		for x := m - 1; x <= m+cw; x++ {
			d := roundRectDist(float64(x)+0.5, float64(y)+0.5, x0, y0, x1, y1, verdictR)
			if cov := clamp01(0.5 - d); cov > 0 {
				c := fill
				if x < m+verdictStripe {
					c = red
				}
				p.blend(x, y, c, cov)
			}
		}
	}
	ink := mix(strongText(s.ui.ChromeBg), red, 0.08)
	f.draw(p, text, -1, m+verdictPadL, f.baseline(m, ch), ink, 1, true)
	return img
}

// verdictH is the verdict block's height.
func (s *story) verdictH() int { return s.cards.verdict.lineH + 2*verdictPadY }

const (
	verdictR      = 10.0
	verdictStripe = 5
	verdictPadL   = verdictStripe + 24
	verdictPadR   = 24
	verdictPadY   = 18
)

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

// drawSprite composites spr with its top-left at at, at opacity alpha.
func drawSprite(p painter, spr *image.RGBA, at image.Point, alpha float64) {
	src := spr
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

// climaxIn is how far the red is in at hot fraction k.
func climaxIn(k float64) float64 { return easeOut(clamp01(k * rippleMS / climaxScaleMS)) }

// drawClimaxBand turns the band's last node and the progress bar (prog px
// long) red, k of the way through the climax's entrance (0..1).
func (s *story) drawClimaxBand(img *image.NRGBA, st *storyStep, k float64, prog int) {
	red, ks := s.danger(), climaxIn(k)
	s.f.drawHotNode(img, s.lastStage(st.idx), red, ks)
	fillRect(img, image.Rect(0, flowBandH-flowTrackH, prog, flowBandH), mix(s.f.pal.accent, red, ks))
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
