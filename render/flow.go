package render

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strconv"

	"golang.org/x/image/font"
)

// A flow is a walk through evidence that was already rendered: each step is a
// finished taker image, drawn pixel for pixel under a stepper band that says
// where the walk is. Nothing in a step is re-laid out, scaled or recoloured —
// the frames have to show the same pixels the PNGs do, or the GIF stops being
// the evidence and becomes an illustration of it.

const (
	// The band matches the weight of the chrome taker already draws: taller
	// than the snap tab bar (38) and the window bar (46), well under Burp's
	// 130px header, so a band over an HTTP capture reads as one more strip of
	// chrome rather than a title slide.
	flowBandH    = 76
	flowTrackH   = 4  // progress track along the band's bottom edge
	flowCircleR  = 16 // step circle radius; a two-digit label still fits
	flowHaloR    = 22 // soft accent disc behind the active circle
	flowRingW    = 2  // outline of a pending circle
	flowLabelGap = 12
	flowConnGap  = 16 // breathing room between a label and the next connector
	flowConnW    = 2
	flowMinConn  = 28
	// Past this a connector stops reading as "next" and becomes a rule; the
	// group is centred instead of stretched across a 2400px canvas.
	flowMaxConn = 320
	flowPadX    = paddingX

	// Timing. A browser clamps a GIF delay under 2cs to 10cs, so every frame
	// is kept at 20ms or longer; 40ms (25fps) is the transition cadence. A
	// transition plays the frames between its two ends, frames-1 of them at
	// ms/frames each: the fade lasts 7×40 = 280ms, the slide 11×40 = 440ms.
	flowFadeFrames  = 8
	flowFadeMS      = 320
	flowSlideFrames = 12
	flowSlideMS     = 480
	flowTickMS      = 60 // target period of one progress-bar step
	flowMinDelayMS  = 20

	// MaxFlowSteps bounds a flow: past eight the labels no longer fit the
	// band of a typical capture, and a walk that long is a report, not a
	// sequence.
	MaxFlowSteps = 8
	MinFlowSteps = 2
)

// MaxImageSide is the largest image side taker produces: browsers stop
// decoding past 32767px, so a frame past it is not evidence anyone can open.
const MaxImageSide = maxImageHeight

// WarnImageSide is where an image stops reading as a screenshot.
const WarnImageSide = warnImageHeight

// Transition names how one step gives way to the next.
type Transition string

const (
	TransitionFade  Transition = "fade"
	TransitionSlide Transition = "slide"
	TransitionNone  Transition = "none"
)

// FlowConfig is one animated walk through rendered evidence.
type FlowConfig struct {
	Steps      []image.Image // the rendered PNGs, in order
	Labels     []string      // one per step
	Theme      *Theme
	Transition Transition
	HoldMS     int // how long each step stays, progress bar included
	LastHoldMS int // the last step's hold
	// Loop is how many times the GIF plays; 0 is forever. Looping forever,
	// the last step hands back to the first with the same kind of transition
	// instead of a hard cut. A finite loop has to end on the last step, where
	// the closing evidence is, so it keeps the cut between plays.
	Loop int
}

// FlowLayout is the canvas a flow draws on, known before any frame is made —
// the CLI refuses an oversized canvas before paying for the frames.
type FlowLayout struct {
	Width, Height int
	BandH         int
}

// LayoutFlow sizes the canvas: as wide as the widest step, as tall as the band
// plus the tallest step. Nothing is scaled to fit — a step that is smaller
// sits centred on the canvas background.
func LayoutFlow(steps []image.Image) FlowLayout {
	w, h := 0, 0
	for _, s := range steps {
		b := s.Bounds()
		w, h = max(w, b.Dx()), max(h, b.Dy())
	}
	return FlowLayout{Width: w, Height: flowBandH + h, BandH: flowBandH}
}

// flow holds what every frame shares: the flattened steps, where each sits,
// and the band's geometry.
type flow struct {
	cfg     *FlowConfig
	lay     FlowLayout
	ui      UIColors
	m       *metrics
	steps   []*image.NRGBA
	content []*image.NRGBA // each step placed on a canvas-wide content area
	band    stepperLayout
	pal     stepperPalette
}

func newFlow(cfg *FlowConfig) (*flow, error) {
	n := len(cfg.Steps)
	if n < MinFlowSteps || n > MaxFlowSteps {
		return nil, fmt.Errorf("a flow takes %d to %d steps, got %d", MinFlowSteps, MaxFlowSteps, n)
	}
	if len(cfg.Labels) != n {
		return nil, fmt.Errorf("%d labels for %d steps", len(cfg.Labels), n)
	}
	m, err := metricsFor()
	if err != nil {
		return nil, err
	}
	theme := cfg.Theme
	if theme == nil {
		theme = DefaultTheme
	}
	f := &flow{cfg: cfg, lay: LayoutFlow(cfg.Steps), ui: theme.UI, m: m}
	if f.lay.Width > MaxImageSide || f.lay.Height > MaxImageSide {
		return nil, fmt.Errorf("the flow canvas would be %dx%d, past the %dpx browsers can decode",
			f.lay.Width, f.lay.Height, MaxImageSide)
	}
	// The canvas around a narrower step is the theme's chrome colour — the
	// margin taker already draws around a window. A step's own corner pixel
	// is no guide: an HTTP capture ends in its 1px outline, and the canvas
	// would turn the colour of a hairline.
	bg := f.ui.ChromeBg
	contentH := f.lay.Height - f.lay.BandH
	for _, s := range cfg.Steps {
		flat := flatten(s, bg)
		f.steps = append(f.steps, flat)
		area := image.NewNRGBA(image.Rect(0, 0, f.lay.Width, contentH))
		fillRect(area, area.Rect, bg)
		b := flat.Bounds()
		x := (f.lay.Width - b.Dx()) / 2
		draw.Draw(area, image.Rect(x, 0, x+b.Dx(), b.Dy()), flat, image.Point{}, draw.Src)
		f.content = append(f.content, area)
	}
	f.pal = newStepperPalette(f.ui)
	f.band = layoutStepper(m, cfg.Labels, f.lay.Width)
	return f, nil
}

// flatten copies a step into an NRGBA at the origin. Taker's own images are
// opaque and come out byte for byte; a PNG with transparency is composited
// over the canvas colour, because a GIF frame has no partial alpha to keep.
func flatten(src image.Image, bg color.NRGBA) *image.NRGBA {
	b := src.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	if n, ok := src.(*image.NRGBA); ok && opaque(n) {
		for y := 0; y < b.Dy(); y++ {
			copy(out.Pix[y*out.Stride:y*out.Stride+b.Dx()*4], n.Pix[n.PixOffset(b.Min.X, b.Min.Y+y):])
		}
		return out
	}
	fillRect(out, out.Rect, bg)
	draw.Draw(out, out.Rect, src, b.Min, draw.Over)
	return out
}

func opaque(img *image.NRGBA) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := img.Pix[img.PixOffset(b.Min.X, y):img.PixOffset(b.Max.X, y)]
		for i := 3; i < len(row); i += 4 {
			if row[i] != 0xff {
				return false
			}
		}
	}
	return true
}

// ── Stepper band ─────────────────────────────────────────────────────────────

// stepperLayout is where each circle, label and connector sits. It is fixed
// for the whole flow: only colours move between frames, so nothing jitters.
type stepperLayout struct {
	cy     int      // circle centre row
	cx     []int    // circle centre column, per step
	labelX []int    // label pen position, per step
	labels []string // labels as drawn (ellipsized when the band is narrow)
	conn   [][2]int // connector span [x0, x1) between step j and j+1
}

// layoutStepper spreads the steps across the band: circle, label, connector,
// circle. Connectors take the slack, between flowMinConn and flowMaxConn; a
// band too narrow for the labels shortens them with an ellipsis rather than
// letting them collide, and drops them as a last resort — the numbered
// circles still carry the sequence.
func layoutStepper(m *metrics, labels []string, width int) stepperLayout {
	n := len(labels)
	l := stepperLayout{cy: (flowBandH - flowTrackH) / 2}
	avail := width - 2*flowPadX
	connMin := (n - 1) * (flowMinConn + 2*flowConnGap)
	circleW := 2*flowCircleR + flowLabelGap

	drawn := append([]string(nil), labels...)
	widths := make([]int, n)
	measure := func() int {
		sum := 0
		for i, s := range drawn {
			// +1: the active label is drawn bold, one pixel wider.
			widths[i] = textWidth(m.uiFace, s) + 1
			if s == "" {
				widths[i] = 0
			}
			sum += widths[i]
		}
		return sum
	}
	sum := measure()
	if n*circleW+sum+connMin > avail {
		// Every label gets an equal share; one that fits keeps its text.
		share := (avail-connMin)/n - circleW
		for i, s := range drawn {
			if share < textWidth(m.uiFace, "M…") {
				drawn[i] = ""
				continue
			}
			drawn[i] = ellipsizeRight(m.uiFace, s, share-1)
		}
		measure() // refresh widths for the shortened labels
	}
	itemW := func(i int) int {
		if drawn[i] == "" {
			return 2 * flowCircleR
		}
		return circleW + widths[i]
	}
	items := 0
	for i := range drawn {
		items += itemW(i)
	}
	conn := flowMinConn
	if n > 1 {
		conn = (avail-items)/(n-1) - 2*flowConnGap
		conn = max(0, min(conn, flowMaxConn))
	}
	group := items + (n-1)*(conn+2*flowConnGap)
	x := max(0, (width-group)/2)
	for i := range drawn {
		l.cx = append(l.cx, x+flowCircleR)
		l.labelX = append(l.labelX, x+circleW)
		x += itemW(i)
		if i < n-1 {
			l.conn = append(l.conn, [2]int{x + flowConnGap, x + flowConnGap + conn})
			x += conn + 2*flowConnGap
		}
	}
	l.labels = drawn
	return l
}

// ellipsizeRight shortens s from the right to fit maxWidth. A step label is
// read from its start ("Petición con token…"), unlike a path, whose tail
// names the file.
func ellipsizeRight(face font.Face, s string, maxWidth int) string {
	if textWidth(face, s) <= maxWidth {
		return s
	}
	const ellipsis = "…"
	r := []rune(s)
	for i := len(r) - 1; i > 0; i-- {
		if t := string(r[:i]) + ellipsis; textWidth(face, t) <= maxWidth {
			return t
		}
	}
	return ellipsis
}

// stepperPalette is the band's colours, derived from the theme's UI set so
// every theme gets a band in its own language.
type stepperPalette struct {
	bg, track, accent   color.NRGBA
	onAccent            color.NRGBA // digit and check mark on a filled circle
	line, ring          color.NRGBA // pending connector and circle outline
	muted, done, bright color.NRGBA // label text by state
}

func newStepperPalette(ui UIColors) stepperPalette {
	p := stepperPalette{
		bg:     ui.TabBarBg,
		track:  ui.TabBorder,
		accent: ui.TabAccent,
		done:   ui.TabText,
	}
	// White on the accent when it reads (vscode blue, Burp orange); a light
	// accent such as Nord's frost takes the band's own dark instead.
	p.onAccent = rgb(0xff, 0xff, 0xff)
	if contrast(p.onAccent, p.accent) < 2.5 {
		p.onAccent = ui.TabBarBg
		if contrast(p.onAccent, p.accent) < 2.5 {
			p.onAccent = rgb(0, 0, 0)
		}
	}
	// A pending label is the tool's quiet voice, like a gap label: dimmed,
	// but kept readable on the band.
	p.muted = readable(ui.LineNumFg, ui.TabText, p.bg)
	p.ring = mix(p.bg, p.muted, 0.55)
	p.line = mix(p.bg, p.muted, 0.35)
	// The active label is brighter than a done one: toward white on a dark
	// band, toward black on a light one.
	extreme := rgb(0xff, 0xff, 0xff)
	if luminance(p.bg) > 0.5 {
		extreme = rgb(0, 0, 0)
	}
	p.bright = mix(p.done, extreme, 0.6)
	return p
}

// drawBand paints the stepper into the top flowBandH rows of img. pos is the
// walk's position: 1 is step two active, 1.5 is halfway from step two to
// step three. Every state is a function of pos, so a transition animates the
// band by stepping pos — connectors fill, circles fill, labels brighten —
// with no special cases for "in between".
func (f *flow) drawBand(img *image.NRGBA, pos float64) {
	p, l, m := f.pal, f.band, f.m
	w := f.lay.Width
	fillRect(img, image.Rect(0, 0, w, flowBandH-flowTrackH), p.bg)
	fillRect(img, image.Rect(0, flowBandH-flowTrackH, w, flowBandH), p.track)

	cy := float64(l.cy)
	for j, c := range l.conn {
		y0 := l.cy - flowConnW/2
		fillRect(img, image.Rect(c[0], y0, c[1], y0+flowConnW), p.line)
		fill := clamp01(pos-float64(j)) * float64(c[1]-c[0])
		fillSpan(img, float64(c[0]), float64(c[0])+fill, y0, y0+flowConnW, p.accent)
	}
	for j := range l.cx {
		fj := float64(j)
		reached := clamp01(pos - fj + 1) // 0 pending … 1 at or past this step
		done := clamp01(pos - fj)        // 0 … 1 once the walk moved past it
		active := clamp01(1 - math.Abs(pos-fj))
		cx := float64(l.cx[j])

		if active > 0 {
			halo := p.accent
			fillDisk(img, cx, cy, flowHaloR, halo, 0.22*active)
		}
		// Outline and fill interpolate together, so a circle filling with
		// accent never shows a seam between its ring and its face.
		fillDisk(img, cx, cy, flowCircleR, mix(p.ring, p.accent, reached), 1)
		inner := float64(flowCircleR - flowRingW)
		fillDisk(img, cx, cy, inner, mix(p.bg, p.accent, reached), 1)

		// The digit leaves before the check arrives: crossfaded together
		// they read as a glyph that is neither.
		digitC := mix(p.muted, p.onAccent, reached)
		if a := clamp01(1 - 2*done); a > 0 {
			num := strconv.Itoa(j + 1)
			tw := textWidth(m.uiFace, num)
			top := l.cy - flowCircleR
			drawString(img, m.uiFace, num, l.cx[j]-tw/2, m.baselineUI(top, 2*flowCircleR), withAlpha(digitC, a))
		}
		if a := clamp01(2*done - 1); a > 0 {
			drawCheck(img, cx, cy, p.onAccent, a)
		}

		label := l.labels[j]
		if label == "" {
			continue
		}
		c := mix(mix(p.muted, p.done, reached), p.bright, active)
		base := m.baselineUI(0, flowBandH-flowTrackH)
		drawString(img, m.uiFace, label, l.labelX[j], base, c)
		// The second pass is the bold smear drawStringBold uses, faded in
		// with the active amount, so the weight change is part of the motion.
		if active > 0 {
			drawString(img, m.uiFace, label, l.labelX[j]+1, base, withAlpha(c, active))
		}
	}
}

func withAlpha(c color.NRGBA, a float64) color.NRGBA {
	c.A = uint8(math.Round(float64(c.A) * clamp01(a)))
	return c
}

// fillSpan paints [x0, x1) of rows [y0, y1) with c, blending the fractional
// end pixel by its coverage: a connector growing by 37.4px per frame moves
// smoothly instead of in whole-pixel steps.
func fillSpan(img *image.NRGBA, x0, x1 float64, y0, y1 int, c color.NRGBA) {
	if x1 <= x0 {
		return
	}
	full := int(math.Floor(x1))
	fillRect(img, image.Rect(int(x0), y0, full, y1), c)
	if frac := x1 - float64(full); frac > 0 {
		for y := y0; y < y1; y++ {
			img.SetNRGBA(full, y, mix(img.NRGBAAt(full, y), c, frac))
		}
	}
}

// fillDisk blends a disc of radius r centred on (cx, cy) — a pixel corner,
// so a disc of radius r spans exactly 2r pixels — with an anti-aliased edge,
// at opacity alpha.
func fillDisk(img *image.NRGBA, cx, cy, r float64, c color.NRGBA, alpha float64) {
	x0, x1 := int(math.Floor(cx-r-1)), int(math.Ceil(cx+r+1))
	y0, y1 := int(math.Floor(cy-r-1)), int(math.Ceil(cy+r+1))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			if cov := clamp01(r-d+0.5) * alpha; cov > 0 {
				img.SetNRGBA(x, y, mix(img.NRGBAAt(x, y), c, cov))
			}
		}
	}
}

// drawCheck strokes the check mark of a finished step: two segments, drawn
// by distance so the stroke is anti-aliased at any angle. The face carries
// no check glyph, and a ✓ drawn from geometry sits on the circle's centre
// where a glyph would sit on a baseline.
func drawCheck(img *image.NRGBA, cx, cy float64, c color.NRGBA, alpha float64) {
	r := float64(flowCircleR)
	ax, ay := cx-0.36*r, cy+0.02*r
	bx, by := cx-0.10*r, cy+0.30*r
	ex, ey := cx+0.38*r, cy-0.28*r
	const half = 1.35 // half the stroke width
	x0, x1 := int(cx-r), int(cx+r)
	y0, y1 := int(cy-r), int(cy+r)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			d := math.Min(segDist(px, py, ax, ay, bx, by), segDist(px, py, bx, by, ex, ey))
			if cov := clamp01(half-d+0.5) * alpha; cov > 0 {
				img.SetNRGBA(x, y, mix(img.NRGBAAt(x, y), c, cov))
			}
		}
	}
}

// segDist is the distance from (px, py) to the segment a–b.
func segDist(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	t := clamp01(((px-ax)*dx + (py-ay)*dy) / (dx*dx + dy*dy))
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
}

// ── Frames ───────────────────────────────────────────────────────────────────

// frame draws the full canvas at walk position pos with the given content
// area. A hold frame is the band at an integer pos over one step's content.
func (f *flow) frame(pos float64, content *image.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, f.lay.Width, f.lay.Height))
	f.drawBand(img, pos)
	copy(img.Pix[flowBandH*img.Stride:], content.Pix)
	return img
}

// resetFrame is a frame of the walk back from the last step to the first.
// That is a restart, not a walk: stepping pos back from the last step would
// light every step in between as active while neither of their captures is
// on screen. The band dips instead: its final state fades out to the bare
// band, then its first state fades in. A straight crossfade overlaid each
// check on its digit, a glyph that is neither.
func (f *flow) resetFrame(a, b int, t float64, content *image.NRGBA) *image.NRGBA {
	img := f.frame(float64(a), content)
	n := flowBandH * img.Stride
	bare := image.NewNRGBA(image.Rect(0, 0, f.lay.Width, flowBandH))
	fillRect(bare, image.Rect(0, 0, f.lay.Width, flowBandH-flowTrackH), f.pal.bg)
	fillRect(bare, image.Rect(0, flowBandH-flowTrackH, f.lay.Width, flowBandH), f.pal.track)
	if t < 0.5 {
		blend(img.Pix[:n], img.Pix[:n], bare.Pix, 2*t)
		return img
	}
	to := image.NewNRGBA(bare.Rect)
	f.drawBand(to, float64(b))
	blend(img.Pix[:n], bare.Pix, to.Pix, 2*t-1)
	return img
}

// fadeContent is a crossfade of two content areas at t (0 → a, 1 → b).
func fadeContent(a, b *image.NRGBA, t float64) *image.NRGBA {
	out := image.NewNRGBA(a.Rect)
	blend(out.Pix, a.Pix, b.Pix, t)
	return out
}

// blend writes the mix of a and b at t into dst, byte by byte, in integer
// 1/256 steps; dst may be a.
func blend(dst, a, b []byte, t float64) {
	w := uint32(math.Round(t * 256))
	for i := range dst {
		dst[i] = uint8((uint32(a[i])*(256-w) + uint32(b[i])*w + 128) >> 8)
	}
}

// slideContent pushes b in over a by shift pixels. dir 1 brings b in from
// the right (request → response, the reading direction); -1 from the left,
// for the walk back to the first step.
func slideContent(a, b *image.NRGBA, shift, dir int) *image.NRGBA {
	out := image.NewNRGBA(a.Rect)
	w := a.Rect.Dx()
	row := w * 4
	for y := 0; y < a.Rect.Dy(); y++ {
		o := out.Pix[y*out.Stride : y*out.Stride+row]
		ar := a.Pix[y*a.Stride : y*a.Stride+row]
		br := b.Pix[y*b.Stride : y*b.Stride+row]
		if dir > 0 {
			// a moves left by shift; b follows, its left edge at w-shift.
			copy(o, ar[shift*4:])
			copy(o[(w-shift)*4:], br[:shift*4])
		} else {
			copy(o[shift*4:], ar[:(w-shift)*4])
			copy(o, br[(w-shift)*4:])
		}
	}
	return out
}

// easeInOut is the cubic ease both transitions use: the motion starts and
// lands softly, which is what makes a slide read as a push, not a jump.
func easeInOut(t float64) float64 {
	if t < 0.5 {
		return 4 * t * t * t
	}
	u := -2*t + 2
	return 1 - u*u*u/2
}
