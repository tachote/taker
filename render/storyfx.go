package render

import (
	"image"
	"image/color"
	"math"
	"strconv"

	"golang.org/x/image/draw"
	"golang.org/x/image/math/f64"
)

// A beat can point at the evidence: the marks carry numbered badges, a
// pinned beat makes its mark pulse, the rest of the evidence dims around
// the marks it speaks of, the view eases in on them, and a callout bubble
// says the beat beside them. All of it is chrome over the composed
// evidence; the zoom scales the composed (redacted) pixels and never draws
// text again.

const (
	spotMS     = 280.0
	zoomMS     = 620.0
	zoomMax    = 1.8
	zoomPad    = 44
	badgeR     = 13.0
	spotPad    = 10
	calloutGap = 30
)

// fxState is everything the beat effects add to a frame. It is comparable,
// so a frame that would come out the same is not drawn twice.
type fxState struct {
	beat   int8 // the beat whose effects show; -1 none
	spotK  int8 // dimming, 0..s.spotSteps
	zoomK  int8 // 0..s.zoomSteps
	pulseK int8 // -1 none, else 0..rippleSteps
}

// region is what beat b points at, in step coordinates: its pinned mark,
// or every mark of the step. Empty when the step has no marks.
func (st *storyStep) region(b int) image.Rectangle {
	if st.Geo == nil || len(st.Geo.Marks) == 0 {
		return image.Rectangle{}
	}
	fx := st.fx(b)
	if fx.Pin > 0 && fx.Pin <= len(st.Geo.Marks) {
		return st.Geo.Marks[fx.Pin-1].Rect
	}
	var r image.Rectangle
	for _, m := range st.Geo.Marks {
		r = r.Union(m.Rect)
	}
	return r
}

// beatSpan is when beat b is on screen, in step time.
func (st *storyStep) beatSpan(b int) (from, to float64) {
	from, to = st.beatAt[b], st.dur
	for _, a := range st.beatAt {
		if a > from && a < to {
			to = a
		}
	}
	return from, to
}

// fxAt is the effects at t ms into the step, with beat b on screen.
func (s *story) fxAt(st *storyStep, b int, t float64) fxState {
	f := fxState{beat: -1, pulseK: -1}
	if b < 0 || st.region(b).Empty() {
		return f
	}
	fx := st.fx(b)
	if fx.Pin == 0 && !fx.Focus && !fx.Callout && !fx.Zoom {
		return f
	}
	f.beat = int8(b)
	from, to := st.beatSpan(b)
	ramp := func(ms float64) float64 {
		ms /= s.speed
		ms = math.Min(ms, (to-from)/2)
		return clamp01(math.Min((t-from)/ms, (to-t)/ms))
	}
	f.spotK = int8(math.Round(easeInOut(ramp(spotMS)) * float64(s.spotSteps())))
	if fx.Zoom {
		f.zoomK = int8(math.Round(easeInOut(ramp(zoomMS)) * float64(s.zoomSteps())))
	}
	if fx.Pin > 0 {
		if k := (t - from) / (rippleMS / s.speed); k < 1 {
			f.pulseK = int8(k * rippleSteps)
		}
	}
	return f
}

// zoomSteps is how finely the zoom is sampled: every frame of a video, a
// coarser walk in a GIF, where each step of it is a whole new frame.
func (s *story) zoomSteps() int {
	if s.fps > 0 {
		return int(math.Round(zoomMS / s.tick))
	}
	return 7
}

// spotSteps is how finely the dimming is sampled. Dimming touches every
// pixel of the area, so in a GIF each level is a whole frame: four carry
// the ease.
func (s *story) spotSteps() int {
	if s.fps > 0 {
		return max(1, int(math.Round(spotMS/s.tick)))
	}
	return 4
}

// peak is the window of the area the zoom shows at its peak: the region,
// padded, at up to zoomMax, kept inside the area.
func (s *story) peak(st *storyStep, b int) (x, y, w, h float64) {
	r := st.region(b).Add(image.Pt(st.ox, 0))
	W, H := float64(s.lay.Width), float64(s.lay.ContentH)
	z := math.Min(zoomMax, math.Min(W/float64(r.Dx()+2*zoomPad), H/float64(r.Dy()+2*zoomPad)))
	z = math.Max(1, z)
	w, h = W/z, H/z
	cx, cy := float64(r.Min.X+r.Max.X)/2, float64(r.Min.Y+r.Max.Y)/2
	x = math.Max(0, math.Min(W-w, cx-w/2))
	y = math.Max(0, math.Min(H-h, cy-h/2))
	return x, y, w, h
}

// view is the window shown at zoom k (0..1): the whole area eased toward
// the peak window. toView maps an area point into the frame.
type zoomView struct{ x, y, z float64 }

func (s *story) viewAt(st *storyStep, f fxState) zoomView {
	if f.zoomK <= 0 {
		return zoomView{z: 1}
	}
	k := float64(f.zoomK) / float64(s.zoomSteps())
	px, py, pw, _ := s.peak(st, int(f.beat))
	w := float64(s.lay.Width) + (pw-float64(s.lay.Width))*k
	return zoomView{x: px * k, y: py * k, z: float64(s.lay.Width) / w}
}

func (v zoomView) rect(r image.Rectangle) image.Rectangle {
	return image.Rect(
		int(math.Round((float64(r.Min.X)-v.x)*v.z)), int(math.Round((float64(r.Min.Y)-v.y)*v.z)),
		int(math.Round((float64(r.Max.X)-v.x)*v.z)), int(math.Round((float64(r.Max.Y)-v.y)*v.z)))
}

// applyFX draws the composed area into dst with the beat's effects.
func (s *story) applyFX(dst, area *image.NRGBA, st *storyStep, f fxState, n narrState, mask *image.Alpha) {
	v := s.viewAt(st, f)
	if v.z == 1 {
		copy(dst.Pix, area.Pix)
	} else {
		// The composed pixels, scaled: the boxes are in them already.
		aff := f64.Aff3{v.z, 0, -v.x * v.z, 0, v.z, -v.y * v.z}
		draw.CatmullRom.Transform(dst, aff, area, area.Rect, draw.Src, nil)
		if mask != nil {
			for y := 0; y < dst.Rect.Dy(); y++ {
				for x := 0; x < dst.Rect.Dx(); x++ {
					mask.SetAlpha(x, y+flowBandH, color.Alpha{0xff})
				}
			}
		}
	}
	if f.beat < 0 {
		return
	}
	b := int(f.beat)
	o := overlay{img: dst, mask: mask, maskDY: flowBandH}
	reg := v.rect(st.region(b).Add(image.Pt(st.ox, 0)))
	if f.spotK > 0 {
		k := float64(f.spotK) / float64(s.spotSteps())
		dim := 0.66
		if luminance(s.ui.ChromeBg) > 0.4 {
			dim = 0.45
		}
		x0, y0 := float64(reg.Min.X-spotPad), float64(reg.Min.Y-spotPad)
		x1, y1 := float64(reg.Max.X+spotPad), float64(reg.Max.Y+spotPad)
		black := color.NRGBA{0, 0, 0, 0xff}
		for y := 0; y < dst.Rect.Dy(); y++ {
			for x := 0; x < dst.Rect.Dx(); x++ {
				d := roundRectDist(float64(x)+0.5, float64(y)+0.5, x0, y0, x1, y1, 10)
				if a := clamp01(d / 6); a > 0 {
					o.blend(x, y, black, a*dim*k)
				}
			}
		}
	}
	if f.pulseK >= 0 {
		k := float64(f.pulseK) / rippleSteps
		grow := 2 + 14*easeOut(k)
		ringRect(o, reg, grow, 2.6, float64(markCornerR)+grow/2, st.Theme.UI.HighlightBorder, 0.95*math.Pow(1-k, 1.3))
	}
	if st.fx(b).Callout && f.spotK > 0 {
		s.drawCallout(o, st, b, reg, float64(f.spotK)/float64(s.spotSteps()), n)
	}
}

// ── Badges ───────────────────────────────────────────────────────────────────

// placeBadges puts each mark's number at the corner of its box that covers
// the least text, never on another badge.
func placeBadges(st *storyStep) []image.Point {
	if st.Geo == nil || st.NoMarks == nil || st.Blank == nil {
		return nil
	}
	ink := func(c image.Point) int {
		n := 0
		r := int(badgeR) + 2
		for y := c.Y - r; y <= c.Y+r; y++ {
			for x := c.X - r; x <= c.X+r; x++ {
				p := image.Pt(x, y)
				if !p.In(st.Final.Rect) {
					n += 4 // off the step: worse than a little ink
					continue
				}
				if st.NoMarks.NRGBAAt(x, y) != st.Blank.NRGBAAt(x, y) {
					n++
				}
			}
		}
		return n
	}
	var out []image.Point
	r := int(badgeR)
	for _, m := range st.Geo.Marks {
		b := m.Rect
		mid := (b.Min.Y + b.Max.Y) / 2
		cands := []image.Point{
			{b.Max.X, b.Min.Y},
			{b.Max.X + r + 6, mid},
			{b.Min.X, b.Min.Y},
			{b.Min.X - r - 6, mid},
			{b.Max.X, b.Max.Y},
			{b.Min.X, b.Max.Y},
		}
		best, bestInk := cands[0], math.MaxInt
		for _, c := range cands {
			n := ink(c)
			for _, o := range out {
				if math.Hypot(float64(o.X-c.X), float64(o.Y-c.Y)) < 3*badgeR {
					n += 1 << 20
				}
			}
			// Never on another mark's box.
			disc := image.Rect(c.X-r-2, c.Y-r-2, c.X+r+3, c.Y+r+3)
			for j, other := range st.Geo.Marks {
				if j != len(out) && disc.Overlaps(other.Rect) {
					n += 1 << 19
				}
			}
			if n < bestInk {
				best, bestInk = c, n
			}
		}
		out = append(out, best)
	}
	return out
}

// drawBadges numbers the marks of the panels whose marks are up.
func (s *story) drawBadges(o overlay, st *storyStep, marks uint8) {
	for i, m := range st.Geo.Marks {
		if marks&(1<<m.Panel) == 0 || i >= len(st.badges) {
			continue
		}
		c := st.badges[i]
		s.drawBadge(o, float64(c.X), float64(c.Y), badgeR, i+1, st.Theme.UI.HighlightBorder, 1)
	}
}

// ── Callout ──────────────────────────────────────────────────────────────────

type side int

const (
	sideRight side = iota
	sideLeft
	sideBelow
	sideAbove
)

// calloutSize is the bubble's size for beat b.
func (s *story) calloutSize(st *storyStep, b int) (w, h int) {
	f := s.fonts.callout
	for _, l := range st.narr[b] {
		w = max(w, f.width(l, false))
	}
	if st.fx(b).Pin > 0 {
		w += s.fonts.pinW()
	}
	return w + 2*calloutPad, len(st.narr[b])*f.lineH + 2*calloutPad - (f.lineH - f.ascent - f.descent)
}

// calloutRect is the bubble beside reg on side sd, kept inside the area.
func (s *story) calloutRect(reg image.Rectangle, w, h int, sd side) image.Rectangle {
	var x, y int
	cy := (reg.Min.Y+reg.Max.Y)/2 - h/2
	switch sd {
	case sideRight:
		x, y = reg.Max.X+calloutGap, cy
	case sideLeft:
		x, y = reg.Min.X-calloutGap-w, cy
	case sideBelow:
		x, y = reg.Min.X, reg.Max.Y+calloutGap
	case sideAbove:
		x, y = reg.Min.X, reg.Min.Y-calloutGap-h
	}
	m := 12
	if sd == sideRight || sd == sideLeft {
		y = max(m, min(y, s.lay.ContentH-m-h))
	} else {
		x = max(m, min(x, s.lay.Width-m-w))
	}
	return image.Rect(x, y, x+w, y+h)
}

// calloutSide picks, once per beat, the side with room: inside the area,
// off the marks, over the least text — judged at the zoom's peak, where
// the bubble is read.
func (s *story) calloutSide(st *storyStep, b int) side {
	if sd, ok := st.sides[b]; ok {
		return sd
	}
	w, h := s.calloutSize(st, b)
	v := zoomView{z: 1}
	if st.fx(b).Zoom {
		px, py, pw, _ := s.peak(st, b)
		v = zoomView{x: px, y: py, z: float64(s.lay.Width) / pw}
	}
	reg := v.rect(st.region(b).Add(image.Pt(st.ox, 0)))
	area := image.Rect(0, 0, s.lay.Width, s.lay.ContentH)
	best, bestScore := sideRight, math.MaxInt
	for _, sd := range []side{sideRight, sideBelow, sideLeft, sideAbove} {
		r := s.calloutRect(reg, w, h, sd)
		score := 0
		if !r.In(area) {
			score += 1 << 24
		}
		if r.Overlaps(reg.Inset(-8)) {
			score += 1 << 22
		}
		for _, m := range st.Geo.Marks {
			if r.Overlaps(v.rect(m.Rect.Add(image.Pt(st.ox, 0))).Inset(-4)) {
				score += 1 << 20
			}
		}
		// Text under the bubble: edges in the step's Final, sampled.
		for y := r.Min.Y; y < r.Max.Y; y += 2 {
			for x := r.Min.X; x < r.Max.X; x += 2 {
				ax, ay := float64(x)/v.z+v.x-float64(st.ox), float64(y)/v.z+v.y
				px, py := int(ax), int(ay)
				if !(image.Point{px + 1, py}).In(st.Final.Rect) || px < 0 {
					continue
				}
				if st.Final.NRGBAAt(px, py) != st.Final.NRGBAAt(px+1, py) {
					score++
				}
			}
		}
		if score < bestScore {
			best, bestScore = sd, score
		}
	}
	st.sides[b] = best
	return best
}

// drawCallout draws beat b in a bubble beside reg, its pointer at reg,
// typed up to n.chars, faded in by k.
func (s *story) drawCallout(o overlay, st *storyStep, b int, reg image.Rectangle, k float64, n narrState) {
	w, h := s.calloutSize(st, b)
	sd := s.calloutSide(st, b)
	r := s.calloutRect(reg, w, h, sd)
	ui := st.Theme.UI
	accent := ui.HighlightBorder
	bg := mix(s.ui.TabBarBg, strongText(s.ui.TabBarBg), 0.07)
	// The pointer: a triangle from the bubble's edge toward the region.
	var tip, b0, b1 [2]float64
	cy := float64(max(r.Min.Y+22, min((reg.Min.Y+reg.Max.Y)/2, r.Max.Y-22)))
	cx := float64(max(r.Min.X+26, min((reg.Min.X+reg.Max.X)/2, r.Max.X-26)))
	switch sd {
	case sideRight:
		tip, b0, b1 = [2]float64{float64(reg.Max.X + 7), cy}, [2]float64{float64(r.Min.X) + 2, cy - 13}, [2]float64{float64(r.Min.X) + 2, cy + 13}
	case sideLeft:
		tip, b0, b1 = [2]float64{float64(reg.Min.X - 7), cy}, [2]float64{float64(r.Max.X) - 2, cy - 13}, [2]float64{float64(r.Max.X) - 2, cy + 13}
	case sideBelow:
		tip, b0, b1 = [2]float64{cx, float64(reg.Max.Y + 7)}, [2]float64{cx - 13, float64(r.Min.Y) + 2}, [2]float64{cx + 13, float64(r.Min.Y) + 2}
	case sideAbove:
		tip, b0, b1 = [2]float64{cx, float64(reg.Min.Y - 7)}, [2]float64{cx - 13, float64(r.Max.Y) - 2}, [2]float64{cx + 13, float64(r.Max.Y) - 2}
	}
	x0, y0, x1, y1 := float64(r.Min.X), float64(r.Min.Y), float64(r.Max.X), float64(r.Max.Y)
	sdf := func(px, py float64) float64 {
		return math.Min(roundRectDist(px, py, x0, y0, x1, y1, 12), triDist(px, py, tip, b0, b1))
	}
	bb := r.Union(image.Rect(int(math.Min(tip[0], b0[0]))-2, int(math.Min(tip[1], b0[1]))-2, int(math.Max(tip[0], b1[0]))+3, int(math.Max(tip[1], b1[1]))+3))
	black := color.NRGBA{0, 0, 0, 0xff}
	for y := bb.Min.Y - 4; y < bb.Max.Y+14; y++ {
		for x := bb.Min.X - 10; x < bb.Max.X+10; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			// A soft shadow below the bubble.
			if d := sdf(px, py-6); d > -12 && d < 12 {
				o.blend(x, y, black, 0.28*k*clamp01(1-(d+4)/12))
			}
			d := sdf(px, py)
			if cov := clamp01(0.5 - d); cov > 0 {
				o.blend(x, y, bg, cov*k)
			}
			if cov := clamp01(1.5 - math.Abs(d+1)); cov > 0 {
				o.blend(x, y, accent, cov*k)
			}
		}
	}
	f := s.fonts.callout
	fg := strongText(bg)
	tx := r.Min.X + calloutPad
	top := r.Min.Y + calloutPad - (f.lineH-f.ascent-f.descent)/2
	if p := st.fx(b).Pin; p > 0 {
		d := float64(f.ascent + f.descent)
		s.drawBadge(o, float64(tx)+d/2, float64(top)+float64(f.lineH)/2, d/2*0.9, p, accent, k)
		tx += s.fonts.pinW()
	}
	left := n.chars
	caretX, caretY := tx, top
	for i, line := range st.narr[b] {
		if left <= 0 && i > 0 {
			break
		}
		y := top + i*f.lineH
		cnt := min(left, len([]rune(line)))
		caretX = f.draw(o, line, cnt, tx, f.baseline(y, f.lineH), fg, k, false)
		caretY = y
		left -= cnt
		if left <= 0 {
			break
		}
	}
	if n.caret {
		base := f.baseline(caretY, f.lineH)
		o.fill(image.Rect(caretX+2, base-f.ascent+2, caretX+5, base+f.descent), accent, 0.9*k)
	}
}

// triDist is the signed distance to a triangle (negative inside).
func triDist(px, py float64, a, b, c [2]float64) float64 {
	seg := func(p, q [2]float64) float64 {
		dx, dy := q[0]-p[0], q[1]-p[1]
		t := clamp01(((px-p[0])*dx + (py-p[1])*dy) / (dx*dx + dy*dy))
		return math.Hypot(px-p[0]-t*dx, py-p[1]-t*dy)
	}
	d := math.Min(seg(a, b), math.Min(seg(b, c), seg(c, a)))
	cross := func(p, q [2]float64) float64 { return (q[0]-p[0])*(py-p[1]) - (q[1]-p[1])*(px-p[0]) }
	s1, s2, s3 := cross(a, b), cross(b, c), cross(c, a)
	if (s1 >= 0 && s2 >= 0 && s3 >= 0) || (s1 <= 0 && s2 <= 0 && s3 <= 0) {
		return -d
	}
	return d
}

// settledFX reports whether the frame shows beat n.beat settled: typed in
// full, with its effects all the way in.
func (s *story) settledFX(st *storyStep, n narrState, f fxState) bool {
	total := 0
	for _, l := range st.narr[n.beat] {
		total += len([]rune(l))
	}
	if n.chars < total {
		return false
	}
	if f.beat < 0 {
		return true
	}
	if int(f.spotK) < s.spotSteps() || f.pulseK >= 0 {
		return false
	}
	return !st.fx(n.beat).Zoom || int(f.zoomK) == s.zoomSteps()
}

// ── Redaction badge ──────────────────────────────────────────────────────────

// redactLabel is the band's count of black boxes, "" when there is nothing
// to declare.
func redactLabel(lang string, n int, asked bool) string {
	if n == 0 && !asked {
		return ""
	}
	if lang == "es" {
		if n == 1 {
			return "1 región redactada"
		}
		return strconv.Itoa(n) + " regiones redactadas"
	}
	if n == 1 {
		return "1 region redacted"
	}
	return strconv.Itoa(n) + " regions redacted"
}

const (
	redactBadgeIcon = 14 // the black box drawn before the count
	redactBadgeGap  = 8
)

// redactBadgeW is the room the badge of st takes, padding included.
func (s *story) redactBadgeW(st *StoryStep) int {
	t := redactLabel(st.Lang, st.Redactions, st.RedactAsked)
	if t == "" {
		return 0
	}
	return s.fonts.chip.width(t, true) + redactBadgeIcon + redactBadgeGap + 2*chipPadX
}

// drawRedactBadge declares the step's redactions at the band's right end:
// a small black box and the count.
func (s *story) drawRedactBadge(img *image.NRGBA, st *storyStep, alpha float64) {
	t := redactLabel(st.Lang, st.Redactions, st.RedactAsked)
	if t == "" || alpha <= 0 {
		return
	}
	f := s.fonts.chip
	p := imgPainter{img}
	bg := s.f.pal.bg
	w := s.redactBadgeW(&st.StoryStep)
	h := f.ascent + f.descent + 12
	x := s.lay.Width - flowPadX - w
	y := (flowBandH-flowTrackH)/2 - h/2
	r := image.Rect(x, y, x+w, y+h)
	pill(p, r, float64(h)/2, mix(bg, color.NRGBA{0, 0, 0, 0xff}, 0.35), s.ui.TabBorder, alpha, alpha, 1.2)
	ix := x + chipPadX
	iy := y + (h-redactBadgeIcon+4)/2
	pill(p, image.Rect(ix, iy, ix+redactBadgeIcon, iy+redactBadgeIcon-4), 2, color.NRGBA{0, 0, 0, 0xff}, s.ui.TabText, alpha, 0.5*alpha, 1)
	f.draw(p, t, -1, ix+redactBadgeIcon+redactBadgeGap, f.baseline(y, h), s.f.pal.done, alpha, true)
}
