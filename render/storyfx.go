package render

import (
	"cmp"
	"image"
	"image/color"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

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
	spotMS         = 280.0
	zoomMS         = 620.0
	zoomMax        = 1.6
	zoomPad        = 44
	badgeR         = 14.0 // half the side of a mark's square badge
	spotPad        = 8    // light kept around a mark and its badge
	badgeScan      = 240  // how far along its row a badge looks for a clear spot
	badgeOnBox     = 4    // what sitting on its own box's edge costs a badge
	badgeInkInMark = 8    // what a marked glyph costs a badge, against 1 outside
	pulseMax       = 8    // how far the pulse ring grows out of its mark
)

// fxState is everything the beat effects add to a frame. It is comparable,
// so a frame that would come out the same is not drawn twice.
type fxState struct {
	beat   int8  // the beat whose effects show; -1 none
	spotK  int16 // dimming, 0..s.spotSteps
	zoomK  int16 // 0..s.zoomSteps
	pulseK int16 // -1 none, else 0..s.rippleSteps()
	hot    int16 // the climax's entrance: -1 none, else 0..s.rippleSteps()
	// The trace: the stop the pointer is at (-1 none), how far it has
	// travelled there, its values' fade, and the whole trace's fade.
	trBeat                 int8
	trMove, trPill, trFade int16
}

// region is what beat b points at, in step coordinates: its pinned mark,
// or every mark of the step. Empty when the step has no marks.
func (st *storyStep) region(b int) image.Rectangle {
	if st.Geo == nil || (len(st.Geo.Marks) == 0 && st.stopOf(b) == nil) {
		return image.Rectangle{}
	}
	fx := st.fx(b)
	if fx.Pin > 0 && fx.Pin <= len(st.pins) {
		return st.Geo.Marks[st.pins[fx.Pin-1]].Rect
	}
	if stop := st.stopOf(b); stop != nil {
		// A trace stop points at its line.
		return stop.ink
	}
	// Every mark; a step with only whole-line highlights points at those.
	var r image.Rectangle
	for _, m := range st.Geo.Marks {
		if !m.Line || len(st.pins) == 0 {
			r = r.Union(m.Rect)
		}
	}
	return r
}

// beatSpan is when beat b is on screen, in step time: up to the next beat,
// and never past the end of its stage.
func (st *storyStep) beatSpan(b int) (from, to float64) {
	from = st.beatAt[b]
	_, to = st.stageSpan(st.beatStage[b])
	for _, a := range st.beatAt {
		if a > from && a < to {
			to = a
		}
	}
	return from, to
}

// calmEnd is when beat b's effects and caret must be settled. On a split
// send step the request's stage rests before the Send button is pressed:
// the spinner and the second stage never reach into its key frame.
func (st *storyStep) calmEnd(b int) float64 {
	from, to := st.beatSpan(b)
	if st.split && st.beatStage[b] == 0 && st.sendAt > from && st.sendAt < to {
		return st.sendAt
	}
	return to
}

// fxSpan is when beat b's effects may play: its span, starting no sooner
// than its marks are on screen (a command's output still to be typed). A
// focus or a zoom never opens on the place a mark will be. Empty when the
// marks come after the beat.
func (st *storyStep) fxSpan(b int) (from, to float64) {
	from, to = st.beatSpan(b)
	if st.stopOf(b) == nil && b < len(st.pulseAt) && st.pulseAt[b] > from {
		from = st.pulseAt[b]
	}
	return from, to
}

// settleMS is how long before the end of its span beat b's effects are
// all the way out: keySettleMS for the last beat of a stage (at most a
// quarter of its span), none for a beat another follows in its stage.
func (s *story) settleMS(st *storyStep, b int) float64 {
	for b2, at := range st.beatAt {
		if b2 != b && st.beatStage[b2] == st.beatStage[b] && at > st.beatAt[b] {
			return 0
		}
	}
	from, _ := st.beatSpan(b)
	calmTo := st.calmEnd(b)
	return math.Min(keySettleMS/s.speed, (calmTo-from)/4)
}

// spotDim and spotDimLight are how far the focus dims the rest of the
// evidence on a dark and on a light surface: enough to lead the eye, not
// so far that the request line and host stop reading.
const (
	spotDim      = 0.5
	spotDimLight = 0.45
)

// keySettleMS is how long a stage rests settled, its effects out, before
// it ends.
const keySettleMS = 450.0

// fxAt is the effects at t ms into the step, with beat b on screen.
func (s *story) fxAt(st *storyStep, b int, t float64) fxState {
	f := s.beatFXAt(st, b, t)
	s.traceAt(st, t, &f)
	return f
}

// beatFXAt is the effects of beat b at t, the trace's left out.
func (s *story) beatFXAt(st *storyStep, b int, t float64) fxState {
	f := fxState{beat: -1, pulseK: -1, hot: -1}
	if b < 0 || st.region(b).Empty() {
		return f
	}
	fx := st.fx(b)
	if fx.Pin == 0 && !fx.Focus && !fx.Callout && !fx.Zoom {
		return f
	}
	from, to := st.fxSpan(b)
	if t < from || from >= to {
		return f
	}
	f.beat = int8(b)
	end := st.calmEnd(b) - s.settleMS(st, b)
	// In over ms, held, and out by end: the last beat of a stage leaves
	// its stage settled for a moment, the frame its key frame is cut from.
	// A run of trace stops goes in once and out once.
	rampOver := func(from, end, ms float64) float64 {
		ms = math.Min(ms/s.speed, (end-from)/2)
		return clamp01(math.Min((t-from)/ms, (end-t)/ms))
	}
	ramp := func(ms float64) float64 { return rampOver(from, end, ms) }
	if st.stopOf(b) != nil {
		lit := func(x BeatFX) bool { return x.Pin > 0 || x.Focus || x.Callout || x.Zoom }
		rf, re := s.traceRun(st, b, lit)
		ramp = func(ms float64) float64 { return rampOver(rf, re, ms) }
	}
	if peak := s.climaxPeak(st, b); s.isClimax(st, b) && t >= peak {
		// The red stays to the outro.
		f.hot = int16(math.Round(math.Min(1, (t-peak)/(rippleMS/s.speed)) * float64(s.rippleSteps())))
	}
	f.spotK = int16(math.Round(easeInOut(ramp(spotMS)) * float64(s.spotSteps())))
	if fx.Zoom {
		k := ramp(zoomMS)
		if st.stopOf(b) != nil {
			rf, re := s.traceRun(st, b, func(x BeatFX) bool { return x.Zoom })
			k = rampOver(rf, re, zoomMS)
		}
		f.zoomK = int16(math.Round(easeInOut(k) * float64(s.zoomSteps())))
	}
	if fx.Pin > 0 || st.noted[b] {
		at := from
		if b < len(st.pulseAt) {
			at = st.pulseAt[b]
		}
		if k := (t - at) / (rippleMS / s.speed); k >= 0 && k < 1 {
			f.pulseK = int16(k * float64(s.rippleSteps()))
		}
	}
	return f
}

// zoomSteps is how finely the zoom is sampled: every frame of a video, a
// coarser walk in a GIF, where each step of it is a whole new frame.
func (s *story) zoomSteps() int {
	if s.fps > 0 {
		return max(1, int(math.Round(zoomMS/s.speed/s.tick)))
	}
	return 7
}

// spotSteps is how finely the dimming is sampled. Dimming touches every
// pixel of the area, so in a GIF each level is a whole frame: four carry
// the ease.
func (s *story) spotSteps() int {
	if s.fps > 0 {
		return max(1, int(math.Round(spotMS/s.speed/s.tick)))
	}
	return 4
}

// lines is the whole of the lines beat b's marks are on, gutter included:
// what the zoom keeps in view so a mark is read in its context.
func (st *storyStep) lines(b int) image.Rectangle {
	reg := st.region(b)
	if reg.Empty() {
		return reg
	}
	if stop := st.stopOf(b); stop != nil {
		// The line whole, the pointer beside it and its values after it.
		out := reg.Union(stop.ink).Union(stop.pill)
		if st.arrowOn(b) {
			out = out.Union(st.arrowRect(st.arrowTip, b))
		}
		return out
	}
	marked := map[[2]int]bool{} // panel, line
	for _, r := range st.Geo.Rows {
		if !r.Gap && r.Rect.Overlaps(reg) {
			for _, m := range st.Geo.Marks {
				if m.Rect.Overlaps(reg) && m.Rect.Overlaps(r.Rect) {
					marked[[2]int{r.Panel, r.Line}] = true
				}
			}
		}
	}
	out := reg
	for _, r := range st.Geo.Rows {
		if r.Gap || !marked[[2]int{r.Panel, r.Line}] {
			continue
		}
		x0, x1 := r.TextX, r.TextX
		if r.Panel < len(st.Geo.Panels) {
			x0 = st.Geo.Panels[r.Panel].Body.Min.X
		}
		for i := len(r.Ink) - 1; i >= 0; i-- {
			if r.Ink[i] {
				x1 = r.Stops[i]
				break
			}
		}
		out = out.Union(image.Rect(x0, r.Rect.Min.Y, x1, r.Rect.Max.Y))
	}
	return out
}

// peak is the window of the area the zoom shows at its peak: centred on
// the marks, at up to zoomMax, never so close that the marked lines (or a
// mark) leave the view, kept inside the area.
func (s *story) peak(st *storyStep, b int) (x, y, w, h float64) {
	off := st.off()
	r := st.region(b).Add(off)
	keep := st.lines(b).Add(off)
	W, H := float64(s.lay.Width), float64(s.lay.ContentH)
	// The watch panel stays at the right of the view: the code is framed
	// in what is left of it.
	hold := 0.0
	if st.hasWatch && st.stopOf(b) != nil {
		hold = watchW + 2*watchEdge
	}
	// A step framed closer already zooms in from there.
	most := math.Max(zoomMax, s.baseView(st).z*fitZoomGain)
	z := math.Min(most, math.Min((W-hold)/float64(keep.Dx()+2*zoomPad), H/float64(keep.Dy()+2*zoomPad)))
	z = math.Max(1, z)
	w, h = W/z, H/z
	hold /= z
	fit := func(c, w, lo, hi, total float64) float64 {
		v := c - w/2
		// The kept span in view, then the area's edges.
		v = math.Max(hi+zoomPad-w, math.Min(v, lo-zoomPad))
		return math.Max(0, math.Min(total-w, v))
	}
	// Below a step shorter than the area is only surface: the view stops
	// half a margin under the step, never showing the empty band.
	bottom := math.Min(H, float64(st.oy+st.Final.Rect.Dy()+st.oy/2))
	x = fit(float64(r.Min.X+r.Max.X)/2+hold/2, w, float64(keep.Min.X), float64(keep.Max.X)+hold, W)
	x = st.snapPane(x, w, keep, W)
	y = fit(float64(r.Min.Y+r.Max.Y)/2, h, float64(keep.Min.Y), float64(keep.Max.Y), bottom)
	y = st.snapTop(y, h, float64(keep.Min.Y), float64(keep.Max.Y), bottom)
	return x, y, w, h
}

// snapPane moves a zoom window off a sliver of the pane beside the marks'
// one: a cut strip of other text at the edge of the view reads as noise.
// The window slides to the pane's edge when the marked lines stay in view.
func (st *storyStep) snapPane(x, w float64, keep image.Rectangle, total float64) float64 {
	off := st.off()
	for _, p := range st.Geo.Panels {
		r := p.Rect.Add(off)
		if !keep.In(r) {
			continue
		}
		lo, hi := float64(r.Min.X), float64(r.Max.X)
		switch {
		case x < lo && lo-x < paneSliver && lo+w >= float64(keep.Max.X)+zoomPad && lo+w <= total:
			return lo
		case x+w > hi && x+w-hi < paneSliver && hi-w <= float64(keep.Min.X)-zoomPad && hi-w >= 0:
			return hi - w
		}
	}
	return x
}

// paneSliver is the widest strip of a neighbouring pane snapPane removes.
const paneSliver = 160

// snapTop moves the top of a zoom window off a text row it would cut in
// half, which reads as a damaged line: up to show the row whole while the
// marked lines (keepMin..keepMax) stay in view, else down to leave it out.
func (st *storyStep) snapTop(y, h, keepMin, keepMax, total float64) float64 {
	for _, r := range st.Geo.Rows {
		top, bot := float64(r.Rect.Min.Y+st.oy), float64(r.Rect.Max.Y+st.oy)
		if r.Gap || y <= top+0.5 || y >= bot-0.5 {
			continue
		}
		if top >= 0 && top+h >= keepMax {
			return top
		}
		if bot <= keepMin && bot+h >= keepMax && bot+h <= total {
			return bot
		}
		return y
	}
	return y
}

// view is the window shown at zoom k (0..1): the whole area eased toward
// the peak window. toView maps an area point into the frame.
type zoomView struct{ x, y, z float64 }

func (s *story) viewAt(st *storyStep, f fxState) zoomView {
	base := s.baseView(st)
	if f.zoomK <= 0 {
		return base
	}
	k := float64(f.zoomK) / float64(s.zoomSteps())
	px, py, pw := s.window(st, f)
	zmax := float64(s.lay.Width) / pw
	if zmax <= base.z+1e-9 {
		if base.z > 1 {
			return base // the step's own framing is as close already
		}
		return zoomView{x: px * k, y: py * k, z: 1}
	}
	// A camera moving in on one point: the scale grows geometrically, so
	// the speed of the zoom reads even, and the window's corner moves in
	// step with its size, so nothing drifts sideways on the way in.
	z := base.z * math.Pow(zmax/base.z, k)
	t := (1/base.z - 1/z) / (1/base.z - 1/zmax)
	return zoomView{x: base.x + (px-base.x)*t, y: base.y + (py-base.y)*t, z: z}
}

// baseView is the view a step is shown in when no beat zooms: the whole
// area, or, for a step much smaller than the area, a closer framing of the
// step (see fitView). A key frame is always cut from the whole area.
func (s *story) baseView(st *storyStep) zoomView {
	if s.flat || st.fit.z <= 1 {
		return zoomView{z: 1}
	}
	return st.fit
}

// fitZoomGain is how much closer than its framing a zoom may take a
// small step.
const fitZoomGain = 1.3

const (
	fitMax = 1.5  // the closest a small step is framed
	fitMin = 1.15 // a framing closer than this is worth the resampling
	fitPad = 30   // surface kept around the step in its framing
)

// fitView frames a step that is much smaller than the area: the flow's
// canvas is as large as its largest step, and a short terminal or a small
// exchange would sit in it as a stamp on a wall. The camera moves in on
// it (up to fitMax); the step is scaled, never rendered again, and its key
// frame stays the render at its own size.
func (s *story) fitView(st *storyStep) zoomView {
	if st.Card && st.Geo == nil {
		return zoomView{z: 1}
	}
	W, H := float64(s.lay.Width), float64(s.lay.ContentH)
	x0 := float64(st.ox - traceRoom(&st.StoryStep))
	x1 := float64(st.ox + st.Final.Rect.Dx() + watchExt(&st.StoryStep))
	y0, y1 := float64(st.oy), float64(st.oy+st.Final.Rect.Dy())
	z := math.Min(fitMax, math.Min(W/(x1-x0+2*fitPad), H/(y1-y0+2*fitPad)))
	if z < fitMin {
		return zoomView{z: 1}
	}
	w, h := W/z, H/z
	x := math.Max(0, math.Min(W-w, (x0+x1)/2-w/2))
	y := math.Max(0, math.Min(H-h, (y0+y1)/2-h/2))
	return zoomView{x: x, y: y, z: z}
}

func (v zoomView) rect(r image.Rectangle) image.Rectangle {
	return image.Rect(
		int(math.Round((float64(r.Min.X)-v.x)*v.z)), int(math.Round((float64(r.Min.Y)-v.y)*v.z)),
		int(math.Round((float64(r.Max.X)-v.x)*v.z)), int(math.Round((float64(r.Max.Y)-v.y)*v.z)))
}

// parallelTransform scales src into dst in horizontal bands. SubImage keeps
// the destination coordinates, so every band uses the same affine transform.
func parallelTransform(dst, src *image.NRGBA, aff f64.Aff3) {
	opaque := true
	for y := src.Rect.Min.Y; y < src.Rect.Max.Y && opaque; y++ {
		for x := src.Rect.Min.X; x < src.Rect.Max.X; x++ {
			if src.Pix[src.PixOffset(x, y)+3] != 0xff {
				opaque = false
				break
			}
		}
	}
	one := func(dst *image.NRGBA) {
		if opaque {
			// Opaque NRGBA bytes are the same premultiplied bytes RGBA holds;
			// the alias takes x/image's typed fast path instead of its
			// interface-at-a-time fallback, with identical output.
			dr := &image.RGBA{Pix: dst.Pix, Stride: dst.Stride, Rect: dst.Rect}
			sr := &image.RGBA{Pix: src.Pix, Stride: src.Stride, Rect: src.Rect}
			draw.CatmullRom.Transform(dr, aff, sr, sr.Rect, draw.Src, nil)
			return
		}
		draw.CatmullRom.Transform(dst, aff, src, src.Rect, draw.Src, nil)
	}
	h := dst.Rect.Dy()
	workers := min(runtime.GOMAXPROCS(0), max(1, h/64))
	if workers <= 1 || dst.Rect.Dx()*h < 256*256 {
		one(dst)
		return
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		y0 := dst.Rect.Min.Y + h*w/workers
		y1 := dst.Rect.Min.Y + h*(w+1)/workers
		if y0 >= y1 {
			continue
		}
		wg.Add(1)
		go func(y0, y1 int) {
			defer wg.Done()
			band := dst.SubImage(image.Rect(dst.Rect.Min.X, y0, dst.Rect.Max.X, y1)).(*image.NRGBA)
			one(band)
		}(y0, y1)
	}
	wg.Wait()
}

// dimSpotlight dims dst outside the rounded light [x0,y0)x[x1,y1). Rows and
// segments known to be fully dimmed or fully lit skip the rounded-rectangle
// distance calculation; the feather evaluates it only in its narrow rim.
func dimSpotlight(dst *image.NRGBA, mask *image.Alpha, x0, y0, x1, y1 float64, veil color.NRGBA, dimK float64) {
	dimK = clamp01(dimK)
	if dimK <= 0 {
		return
	}
	wFull := uint32(math.Round(dimK * 256))
	if wFull == 0 {
		return
	}
	invFull := 256 - wFull
	vr, vg, vb := uint32(veil.R)*wFull, uint32(veil.G)*wFull, uint32(veil.B)*wFull
	inX0 := int(math.Ceil(x0 + 10))
	inX1 := int(math.Floor(x1 - 10))
	inY0 := int(math.Ceil(y0 + 10))
	inY1 := int(math.Floor(y1 - 10))
	outX0 := int(math.Floor(x0 - 15))
	outX1 := int(math.Ceil(x1 + 15))
	outY0 := int(math.Floor(y0 - 15))
	outY1 := int(math.Ceil(y1 + 15))
	r := dst.Rect
	blend := func(x, y int, w uint32) {
		i := dst.PixOffset(x, y)
		inv := 256 - w
		dst.Pix[i] = uint8((uint32(dst.Pix[i])*inv + uint32(veil.R)*w + 128) >> 8)
		dst.Pix[i+1] = uint8((uint32(dst.Pix[i+1])*inv + uint32(veil.G)*w + 128) >> 8)
		dst.Pix[i+2] = uint8((uint32(dst.Pix[i+2])*inv + uint32(veil.B)*w + 128) >> 8)
		dst.Pix[i+3] = uint8((uint32(dst.Pix[i+3])*inv + uint32(veil.A)*w + 128) >> 8)
		if mask != nil {
			mask.Pix[mask.PixOffset(x, y+flowBandH)] = 0xff
		}
	}
	fullRow := func(y, xa, xb int) {
		xa, xb = max(xa, r.Min.X), min(xb, r.Max.X)
		if xa >= xb {
			return
		}
		i := dst.PixOffset(xa, y)
		mi := 0
		if mask != nil {
			mi = mask.PixOffset(xa, y+flowBandH)
		}
		for x := xa; x < xb; x++ {
			dst.Pix[i] = uint8((uint32(dst.Pix[i])*invFull + vr + 128) >> 8)
			dst.Pix[i+1] = uint8((uint32(dst.Pix[i+1])*invFull + vg + 128) >> 8)
			dst.Pix[i+2] = uint8((uint32(dst.Pix[i+2])*invFull + vb + 128) >> 8)
			dst.Pix[i+3] = uint8((uint32(dst.Pix[i+3])*invFull + uint32(veil.A)*wFull + 128) >> 8)
			if mask != nil {
				mask.Pix[mi] = 0xff
				mi++
			}
			i += 4
		}
	}
	rows := func(ya, yb int) {
		for y := max(ya, r.Min.Y); y < min(yb, r.Max.Y); y++ {
			if y < outY0 || y >= outY1 {
				fullRow(y, r.Min.X, r.Max.X)
				continue
			}
			fullRow(y, r.Min.X, outX0)
			fullRow(y, outX1, r.Max.X)
			xa, xb := max(r.Min.X, outX0), min(r.Max.X, outX1)
			insideY := y >= inY0 && y < inY1
			for x := xa; x < xb; x++ {
				if insideY && x >= inX0 && x < inX1 {
					continue
				}
				d := roundRectDist(float64(x)+0.5, float64(y)+0.5, x0, y0, x1, y1, 10)
				u := clamp01(d / 14)
				if a := u * u * (3 - 2*u); a > 0 {
					if w := uint32(math.Round(a * dimK * 256)); w > 0 {
						blend(x, y, w)
					}
				}
			}
		}
	}
	workers := 1
	if r.Dx()*r.Dy() >= 256*256 {
		workers = min(runtime.GOMAXPROCS(0), r.Dy())
	}
	if workers <= 1 {
		rows(r.Min.Y, r.Max.Y)
		return
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		a := r.Min.Y + r.Dy()*w/workers
		b := r.Min.Y + r.Dy()*(w+1)/workers
		if a >= b {
			continue
		}
		wg.Add(1)
		go func(a, b int) {
			defer wg.Done()
			rows(a, b)
		}(a, b)
	}
	wg.Wait()
}

// applyFX draws the composed area into dst with the beat's effects.
// The mark badges of the panels in badges go on top, at full strength:
// the dimming never greys a letter a beat names.
func (s *story) applyFX(dst, area *image.NRGBA, st *storyStep, f fxState, n narrState, mask *image.Alpha, badges uint8) {
	v := s.viewAt(st, f)
	if v.z == 1 {
		copy(dst.Pix, area.Pix)
	} else {
		// The composed pixels, scaled: the boxes are in them already. The
		// same area in the same view is scaled once: while only the
		// narration types, or an overlay moves, the pixels are a copy.
		if c := &s.scaled; c.ok && c.v == v && c.of == area && len(c.pix) == len(dst.Pix) {
			copy(dst.Pix, c.pix)
		} else {
			aff := f64.Aff3{v.z, 0, -v.x * v.z, 0, v.z, -v.y * v.z}
			parallelTransform(dst, area, aff)
			c.pix = append(c.pix[:0], dst.Pix...)
			c.v, c.of, c.ok = v, area, true
		}
		if mask != nil {
			pix := mask.Pix[flowBandH*mask.Stride : (flowBandH+dst.Rect.Dy())*mask.Stride]
			for i := range pix {
				pix[i] = 0xff
			}
		}
	}
	o := overlay{img: dst, mask: mask, maskDY: flowBandH}
	defer s.drawBadges(o, st, v, badges)
	if f.beat < 0 {
		s.drawTrace(o, st, f, v)
		return
	}
	b := int(f.beat)
	reg := v.rect(st.region(b).Add(st.off()))
	if f.spotK > 0 {
		// The light takes the marked lines whole, so the words around a
		// mark still read, and the badges of the marks the beat names.
		lit := reg.Union(v.rect(st.lines(b).Add(st.off())))
		if stop := st.stopOf(b); stop != nil && int(f.trBeat) == b {
			// The light follows the pointer.
			y0, y1 := s.traceBand(st, f)
			off := st.off()
			band := v.rectF(float64(stop.band.Min.X+off.X), y0+float64(off.Y), float64(stop.band.Max.X+off.X), y1+float64(off.Y))
			lit = band.Union(v.rect(stop.ink.Union(stop.pill).Add(off)))
			if w := stop.watch; st.hasWatch && w != nil {
				lit = lit.Union(s.watchRect(st, f, w))
			}
			if st.arrowOn(b) {
				ar := st.arrowRect(st.arrowTip, b)
				ar.Min.Y, ar.Max.Y = int(y0), int(y1)
				lit = lit.Union(v.rect(ar.Add(off)))
			}
		}
		for _, j := range st.beatBadges(b) {
			if badges&(1<<st.Geo.Marks[st.pins[j]].Panel) != 0 {
				lit = lit.Union(st.badgeRect(j, v))
			}
		}
		k := float64(f.spotK) / float64(s.spotSteps())
		// A dark surface dims to black; a light one is veiled in its own
		// colour, which greys nothing: the rest fades back.
		veil, dim := color.NRGBA{0, 0, 0, 0xff}, spotDim
		if luminance(s.ui.ChromeBg) > 0.4 {
			veil, dim = s.ui.ChromeBg, spotDimLight
		}
		x0, y0 := float64(lit.Min.X-spotPad), float64(lit.Min.Y-spotPad)
		x1, y1 := float64(lit.Max.X+spotPad), float64(lit.Max.Y+spotPad)
		dimSpotlight(dst, mask, x0, y0, x1, y1, veil, dim*k)
	}
	s.drawTrace(o, st, f, v)
	if f.pulseK >= 0 {
		k := float64(f.pulseK) / float64(s.rippleSteps())
		grow := 2 + (pulseMax-2)*easeOutQuart(k)
		ringRect(o, reg, grow, 2.6, float64(markCornerR)+grow/2, st.Theme.UI.HighlightBorder, 0.95*math.Pow(1-k, 1.3))
	}
	// A bubble is placed for the view it is read in: a zooming beat's
	// shows once the zoom is all the way in.
	if st.fx(b).Callout && f.spotK > 0 && (!st.fx(b).Zoom || int(f.zoomK) == s.zoomSteps()) {
		s.drawCallout(o, st, b, float64(f.spotK)/float64(s.spotSteps()), n)
	}
}

// ── Badges ───────────────────────────────────────────────────────────────────

// placeBadges puts each pinnable mark's letter where it covers the least
// text, never on another badge. The marked text is the evidence, so a
// glyph inside the box, or a line number, costs more than other text;
// another box, mark or redaction, far more. A whole-line
// highlight gets none.
func placeBadges(st *storyStep) []image.Point {
	if st.Geo == nil || st.NoMarks == nil || st.Blank == nil {
		return nil
	}
	var box image.Rectangle // the mark being placed
	textX := 0              // where its pane's text starts: the gutter is left of it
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
					if p.In(box) || p.X < textX {
						// The marked text, or a line number: what
						// the reader cites.
						n += badgeInkInMark - 1
					}
				}
			}
		}
		return n
	}
	var out []image.Point
	r := int(badgeR)
	for _, mi := range st.pins {
		m := st.Geo.Marks[mi]
		b := m.Rect
		box = b
		textX = 0
		for _, row := range st.Geo.Rows {
			if row.Panel == m.Panel && row.Line > 0 && (textX == 0 || row.TextX < textX) {
				textX = row.TextX
			}
		}
		mid := (b.Min.Y + b.Max.Y) / 2
		cands := []image.Point{
			{b.Max.X, b.Min.Y},
			{b.Max.X + r + 6, mid},
			{b.Min.X, b.Min.Y},
			{b.Min.X - r - 6, mid},
			{b.Max.X, b.Max.Y},
			{b.Min.X, b.Max.Y},
			// On the box's edge, inside: for a box as wide as its pane.
			{b.Max.X - r - 6, b.Max.Y},
			{b.Max.X - r - 6, b.Min.Y},
			// Just outside the box, above or below it: clear of the
			// marked text when the line next to it is short or blank.
			{b.Max.X - r, b.Min.Y - r - 2},
			{b.Min.X + r, b.Min.Y - r - 2},
			{b.Max.X - r, b.Max.Y + r + 2},
			{b.Min.X + r, b.Max.Y + r + 2},
		}
		// Dense text can leave every spot near the box on a glyph. Then
		// the spot along the mark's own row, past the end of the line or
		// before its start, that covers the least.
		for _, dir := range []int{1, -1} {
			x0 := b.Max.X + r + 6
			if dir < 0 {
				x0 = b.Min.X - r - 6
			}
			best, bestInk := image.Pt(x0, mid), math.MaxInt
			for d := 0; d <= badgeScan && bestInk > 0; d += 2 {
				c := image.Pt(x0+dir*d, mid)
				if n := ink(c); n < bestInk {
					best, bestInk = c, n
				}
			}
			cands = append(cands, best)
		}
		// The badge stays inside the mark's pane: not on the splitter,
		// not over the other pane or the header.
		pane := st.Final.Rect
		if m.Panel < len(st.Geo.Panels) {
			pane = st.Geo.Panels[m.Panel].Body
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
			if !disc.In(pane) {
				n += 1 << 21
			}
			for j, other := range st.Geo.Marks {
				if j != mi && disc.Overlaps(other.Rect) {
					n += 1 << 19
				}
			}
			// Nor on a redaction box: its tag names the secret.
			for _, rd := range st.Geo.Redactions {
				if disc.Overlaps(rd) {
					n += 1 << 18
				}
			}
			// A badge on its own box's edge hides the edge: a clear
			// spot beside the box is better, at the same ink.
			if image.Rect(c.X-r, c.Y-r, c.X+r+1, c.Y+r+1).Overlaps(b) {
				n += badgeOnBox
			}
			if n < bestInk {
				best, bestInk = c, n
			}
		}
		out = append(out, best)
	}
	return out
}

// drawBadges letters the marks of the panels whose marks are up, at their
// place in view v, at one size whatever the zoom.
func (s *story) drawBadges(o overlay, st *storyStep, v zoomView, marks uint8) {
	for j, mi := range st.pins {
		if marks&(1<<st.Geo.Marks[mi].Panel) == 0 || j >= len(st.badges) {
			continue
		}
		x, y := st.badgeAt(j, v)
		s.drawMarkBadge(o, x, y, badgeR, st.letter(j), st.Theme.UI.HighlightBorder, 1)
	}
}

// badgeAt is the centre of pinnable mark j's badge in view v, in area
// coordinates.
func (st *storyStep) badgeAt(j int, v zoomView) (x, y float64) {
	c := st.badges[j]
	return (float64(c.X+st.ox) - v.x) * v.z, (float64(c.Y+st.oy) - v.y) * v.z
}

// badgeRect is the box of pinnable mark j's badge in view v, in frame
// coordinates.
func (st *storyStep) badgeRect(j int, v zoomView) image.Rectangle {
	if j >= len(st.badges) {
		return image.Rectangle{}
	}
	x, y := st.badgeAt(j, v)
	r := badgeR + 2
	return image.Rect(int(math.Floor(x-r)), int(math.Floor(y-r)), int(math.Ceil(x+r)), int(math.Ceil(y+r)))
}

// beatBadges are the pinnable marks (by j) beat b points at: its pin, or
// every one.
func (st *storyStep) beatBadges(b int) []int {
	if p := st.fx(b).Pin; p > 0 && p <= len(st.pins) {
		return []int{p - 1}
	}
	if st.fx(b).Line > 0 {
		return st.lineMarks(b)
	}
	out := make([]int, len(st.pins))
	for j := range out {
		out[j] = j
	}
	return out
}

// ── Callout ──────────────────────────────────────────────────────────────────

// A callout bubble is evidence chrome: it and its pointer go only where the
// evidence shows nothing — space cells, past the end of a line, free area
// of a pane — never over a glyph, a redaction box, a mark or its badge.
// Each callout beat finds, once, the free rectangle nearest its mark; with
// none, the beat is said in the narration card instead and its mark
// pulses.

const (
	calloutMinW   = 300 // the narrowest a bubble is rewrapped to
	calloutGapMin = 16  // room for the pointer between the bubble and the mark
	calloutGapMax = 120 // past this the bubble no longer reads as the mark's
	calloutClear  = 4   // free margin kept around the bubble
	calloutStep   = 4   // the grid the bubble is placed on
)

// calloutPlace is where a callout beat's bubble goes, in the coordinates of
// the view it is read in (the zoom's peak when the beat zooms).
type calloutPlace struct {
	rect        image.Rectangle
	tip, b0, b1 [2]float64
}

// peakView is the view beat b is read in: its zoom's peak, or the area.
func (s *story) peakView(st *storyStep, b int) zoomView {
	base := s.baseView(st)
	if !st.fx(b).Zoom {
		return base
	}
	px, py, pw, _ := s.peak(st, b)
	if w, ok := st.trWin[b]; ok {
		px, py, pw = w[0], w[1], w[2]
	}
	if z := float64(s.lay.Width) / pw; z > base.z {
		return zoomView{x: px, y: py, z: z}
	}
	return base
}

// occupied is a summed-area table of the evidence's taken pixels in view v:
// everything of the step outside its panes' bodies, every ink cell, gap band,
// line number, redaction box, mark and badge. Area outside the step is free.
type occupied struct {
	w, h int
	sum  []int32 // (w+1)*(h+1)
	px   []bool
}

func (s *story) occupancy(st *storyStep, v zoomView) *occupied {
	W, H := s.lay.Width, s.lay.ContentH
	px := make([]bool, W*H)
	off := st.off()
	area := image.Rect(0, 0, W, H)
	set := func(r image.Rectangle, on bool) {
		r = v.rect(r.Add(off)).Intersect(area)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			row := px[y*W:]
			for x := r.Min.X; x < r.Max.X; x++ {
				row[x] = on
			}
		}
	}
	set(st.Final.Rect, true)
	for _, p := range st.Geo.Panels {
		set(p.Body, false)
	}
	for _, r := range st.Geo.Rows {
		if r.Gap {
			set(r.Rect, true)
			continue
		}
		if !r.Continuation && r.Panel < len(st.Geo.Panels) {
			set(image.Rect(st.Geo.Panels[r.Panel].Body.Min.X, r.Rect.Min.Y, r.TextX, r.Rect.Max.Y), true)
		}
		for i, ink := range r.Ink {
			if ink {
				set(r.Cell(i), true)
			}
		}
	}
	for _, box := range st.Geo.Redactions {
		set(box, true)
	}
	for _, m := range st.Geo.Marks {
		set(m.Rect.Inset(-4), true)
	}
	for _, b := range st.stopBeats {
		set(st.stops[b].pill.Inset(-6), true)
		if st.arrowOn(b) {
			set(st.arrowRect(st.arrowTip, b), true)
		}
	}
	br := int(badgeR) + 3
	for _, c := range st.badges {
		set(image.Rect(c.X-br, c.Y-br, c.X+br+1, c.Y+br+1), true)
	}
	o := &occupied{w: W, h: H, px: px, sum: make([]int32, (W+1)*(H+1))}
	for y := 0; y < H; y++ {
		var line int32
		for x := 0; x < W; x++ {
			if px[y*W+x] {
				line++
			}
			o.sum[(y+1)*(W+1)+x+1] = o.sum[y*(W+1)+x+1] + line
		}
	}
	return o
}

// free reports whether r holds no taken pixel; outside the area is taken.
func (o *occupied) free(r image.Rectangle) bool {
	if r.Min.X < 0 || r.Min.Y < 0 || r.Max.X > o.w || r.Max.Y > o.h {
		return false
	}
	at := func(x, y int) int32 { return o.sum[y*(o.w+1)+x] }
	return at(r.Max.X, r.Max.Y)-at(r.Min.X, r.Max.Y)-at(r.Max.X, r.Min.Y)+at(r.Min.X, r.Min.Y) == 0
}

// takenUnder reports whether any pixel the triangle covers is taken.
func (o *occupied) takenUnder(tip, b0, b1 [2]float64) bool {
	x0 := int(math.Floor(math.Min(tip[0], math.Min(b0[0], b1[0])))) - 2
	x1 := int(math.Ceil(math.Max(tip[0], math.Max(b0[0], b1[0])))) + 2
	y0 := int(math.Floor(math.Min(tip[1], math.Min(b0[1], b1[1])))) - 2
	y1 := int(math.Ceil(math.Max(tip[1], math.Max(b0[1], b1[1])))) + 2
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if triDist(float64(x)+0.5, float64(y)+0.5, tip, b0, b1) > 1.5 {
				continue
			}
			if x < 0 || y < 0 || x >= o.w || y >= o.h || o.px[y*o.w+x] {
				return true
			}
		}
	}
	return false
}

// calloutLines wraps beat b's text for a bubble at most w wide.
func (s *story) calloutLines(st *storyStep, b, w int) []string {
	f := s.fonts.callout
	w -= 2 * calloutPad
	if st.fx(b).Pin > 0 {
		w -= s.fonts.pinW()
	}
	return wrapBy(st.Beats[b], w, func(t string) int { return f.width(t, false) }, f.runeW(' ', false))
}

// calloutBox is the bubble's size for lines.
func (s *story) calloutBox(st *storyStep, b int, lines []string) (w, h int) {
	f := s.fonts.callout
	for _, l := range lines {
		w = max(w, f.width(l, false))
	}
	if st.fx(b).Pin > 0 {
		w += s.fonts.pinW()
	}
	return w + 2*calloutPad, len(lines)*f.lineH + 2*calloutPad - (f.lineH - f.ascent - f.descent)
}

// pointer is the bubble r's pointer toward reg: from the edge facing it to
// just off the mark. ok is false when the bubble does not face reg across a
// clear gap of the right size.
func pointer(r, reg image.Rectangle) (tip, b0, b1 [2]float64, gap int, ok bool) {
	dxR, dxL := r.Min.X-reg.Max.X, reg.Min.X-r.Max.X
	dyB, dyA := r.Min.Y-reg.Max.Y, reg.Min.Y-r.Max.Y
	clampf := func(v, lo, hi int) float64 { return float64(max(lo, min(v, hi))) }
	const half, tipOff = 11, 7
	switch {
	case dxR > 0 && dyB <= 0 && dyA <= 0, dxL > 0 && dyB <= 0 && dyA <= 0:
		by := clampf((reg.Min.Y+reg.Max.Y)/2, r.Min.Y+half+10, r.Max.Y-half-10)
		ty := clampf(int(by), reg.Min.Y+3, reg.Max.Y-3)
		if dxR > 0 {
			gap = dxR
			tip, b0, b1 = [2]float64{float64(reg.Max.X + tipOff), ty}, [2]float64{float64(r.Min.X) + 2, by - half}, [2]float64{float64(r.Min.X) + 2, by + half}
		} else {
			gap = dxL
			tip, b0, b1 = [2]float64{float64(reg.Min.X - tipOff), ty}, [2]float64{float64(r.Max.X) - 2, by - half}, [2]float64{float64(r.Max.X) - 2, by + half}
		}
	case dyB > 0 && dxR <= 0 && dxL <= 0, dyA > 0 && dxR <= 0 && dxL <= 0:
		bx := clampf((reg.Min.X+reg.Max.X)/2, r.Min.X+half+16, r.Max.X-half-16)
		tx := clampf(int(bx), reg.Min.X+3, reg.Max.X-3)
		if dyB > 0 {
			gap = dyB
			tip, b0, b1 = [2]float64{tx, float64(reg.Max.Y + tipOff)}, [2]float64{bx - half, float64(r.Min.Y) + 2}, [2]float64{bx + half, float64(r.Min.Y) + 2}
		} else {
			gap = dyA
			tip, b0, b1 = [2]float64{tx, float64(reg.Min.Y - tipOff)}, [2]float64{bx - half, float64(r.Max.Y) - 2}, [2]float64{bx + half, float64(r.Max.Y) - 2}
		}
	default:
		return tip, b0, b1, 0, false
	}
	return tip, b0, b1, gap, gap >= calloutGapMin && gap <= calloutGapMax
}

// placeCallout finds beat b's bubble: the free rectangle nearest its mark,
// trying narrower wraps of the text, with a pointer over free pixels only.
// It returns the lines the bubble shows, or false when nothing fits.
func (s *story) placeCallout(st *storyStep, b int) (calloutPlace, []string, bool) {
	v := s.peakView(st, b)
	occ := s.occupancy(st, v)
	reg := v.rect(st.region(b).Add(st.off()))
	type cand struct {
		score float64
		r     image.Rectangle
		lines []string
	}
	var cands []cand
	seen := map[[2]int]bool{}
	for ww := calloutMaxW; ww >= calloutMinW; ww -= 40 {
		lines := s.calloutLines(st, b, ww)
		if len(lines) > CalloutMaxLines {
			break
		}
		w, h := s.calloutBox(st, b, lines)
		if seen[[2]int{w, h}] {
			continue
		}
		seen[[2]int{w, h}] = true
		for y := calloutClear; y+h+calloutClear <= occ.h; y += calloutStep {
			for x := calloutClear; x+w+calloutClear <= occ.w; x += calloutStep {
				r := image.Rect(x, y, x+w, y+h)
				tip, b0, _, gap, ok := pointer(r, reg)
				if !ok || !occ.free(r.Inset(-calloutClear)) {
					continue
				}
				// Close to the mark, the pointer short and square to the
				// bubble, the text on few lines.
				slant := math.Abs(tip[0]-b0[0]) + math.Abs(tip[1]-b0[1]) - float64(gap)
				cands = append(cands, cand{float64(gap) + 0.6*math.Abs(slant) + 10*float64(len(lines)), r, lines})
			}
		}
	}
	slices.SortStableFunc(cands, func(a, b cand) int { return cmp.Compare(a.score, b.score) })
	for _, c := range cands {
		tip, b0, b1, _, _ := pointer(c.r, reg)
		if occ.takenUnder(tip, b0, b1) {
			continue
		}
		return calloutPlace{rect: c.r, tip: tip, b0: b0, b1: b1}, c.lines, true
	}
	return calloutPlace{}, nil, false
}

// noteLine is the narration card's line while a bubble says the beat: a
// muted pointer to it, so the card does not sit empty.
func noteLine(lang string, letters []string) string {
	switch {
	case lang == "es" && len(letters) == 1:
		return "Ver la nota junto a la marca " + letters[0]
	case lang == "es":
		return "Ver la nota junto a las marcas"
	case len(letters) == 1:
		return "See the note beside mark " + letters[0]
	}
	return "See the note beside the marks"
}

// drawCallout draws beat b in its bubble, typed up to n.chars, faded in by k.
func (s *story) drawCallout(o overlay, st *storyStep, b int, k float64, n narrState) {
	pl, ok := st.callouts[b]
	if !ok {
		return
	}
	r, tip, b0, b1 := pl.rect, pl.tip, pl.b0, pl.b1
	accent := st.Theme.UI.HighlightBorder
	bg := mix(s.ui.TabBarBg, strongText(s.ui.TabBarBg), 0.07)
	x0, y0, x1, y1 := float64(r.Min.X), float64(r.Min.Y), float64(r.Max.X), float64(r.Max.Y)
	sdf := func(px, py float64) float64 {
		return math.Min(roundRectDist(px, py, x0, y0, x1, y1, 12), triDist(px, py, tip, b0, b1))
	}
	// No shadow: everything drawn stays inside the free rectangle and the
	// pointer, both checked against the evidence.
	bb := r.Union(image.Rect(int(math.Min(tip[0], math.Min(b0[0], b1[0])))-2, int(math.Min(tip[1], math.Min(b0[1], b1[1])))-2,
		int(math.Max(tip[0], math.Max(b0[0], b1[0])))+3, int(math.Max(tip[1], math.Max(b0[1], b1[1])))+3))
	for y := bb.Min.Y; y < bb.Max.Y; y++ {
		for x := bb.Min.X; x < bb.Max.X; x++ {
			d := sdf(float64(x)+0.5, float64(y)+0.5)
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
	if p := st.fx(b).Pin; p > 0 && p <= len(st.pins) {
		d := float64(f.ascent + f.descent)
		s.drawMarkBadge(o, float64(tx)+d/2, float64(top)+float64(f.lineH)/2, d/2*0.9, st.letter(p-1), accent, k)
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
		o.fill(image.Rect(caretX+2, base-f.ascent+2, caretX+5, base+f.descent), accent, n.caretOpacity()*k)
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

// stepRedactLabel counts what the reader cares about: the values hidden,
// by name, when the flow tags its boxes ("2 valores redactados: S1, S2");
// one value wrapped over two lines is still one. Untagged boxes are
// counted as regions.
func stepRedactLabel(st *StoryStep) string {
	var names []string
	seen := map[string]bool{}
	for _, t := range st.Tags {
		if t.Tag != "" && !seen[t.Tag] {
			seen[t.Tag] = true
			names = append(names, t.Tag)
		}
	}
	if len(names) == 0 || len(st.Tags) != st.Redactions {
		return redactLabel(st.Lang, st.Redactions, st.RedactAsked)
	}
	n := len(names)
	var t string
	switch {
	case st.Lang == "es" && n == 1:
		t = "1 valor redactado"
	case st.Lang == "es":
		t = strconv.Itoa(n) + " valores redactados"
	case n == 1:
		t = "1 value redacted"
	default:
		t = strconv.Itoa(n) + " values redacted"
	}
	if n <= 3 {
		t += ": " + strings.Join(names, ", ")
	}
	return t
}

const (
	redactBadgeIcon = 14 // the black box drawn before the count
	redactBadgeGap  = 8
)

// redactBadgeW is the room the badge of st takes, padding included.
func (s *story) redactBadgeW(st *StoryStep) int {
	t := stepRedactLabel(st)
	if t == "" {
		return 0
	}
	return s.fonts.redact.width(t, true) + redactBadgeIcon + redactBadgeGap + 2*chipPadX
}

// drawRedactBadge declares the step's redactions at the band's right end:
// a small black box and the count.
func (s *story) drawRedactBadge(img *image.NRGBA, st *storyStep, alpha float64) {
	t := stepRedactLabel(&st.StoryStep)
	if t == "" || alpha <= 0 {
		return
	}
	f := s.fonts.redact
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
