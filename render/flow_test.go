package render

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"strings"
	"testing"

	"github.com/tachote/taker/highlight"
)

// flatStep is a synthetic step: a flat panel with a few bars, well under 256
// colours, so a GIF frame of it must decode to exactly its pixels.
func flatStep(w, h int, bg color.NRGBA, bars ...color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	fillRect(img, img.Rect, bg)
	for i, c := range bars {
		y := 10 + i*12
		fillRect(img, image.Rect(8+i*5, y, w-8, y+6), c)
	}
	return img
}

// codeStep is a real taker image: the snap renderer's output, anti-aliased
// text and all, which carries far more than 256 colours.
func codeStep(t *testing.T) *image.NRGBA {
	t.Helper()
	src := strings.Repeat("func handler(w http.ResponseWriter, r *http.Request) {\n\tq := r.URL.Query().Get(\"id\") // \"admin\"\n}\n", 4)
	lines, err := highlight.Tokenize(src, "go", "x.go", DefaultTheme.Chroma)
	if err != nil {
		t.Fatal(err)
	}
	img, err := Render(&Config{Lines: lines, Title: "x.go", Theme: DefaultTheme, HighlightLines: highlight.Marks{2: {{}}}})
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// playback decodes a GIF and composites it the way a viewer does (every
// frame here uses disposal none), returning the canvas after each frame and
// when that frame starts, in ms.
func playback(t *testing.T, data []byte) (*gif.GIF, []*image.NRGBA, []int) {
	t.Helper()
	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode gif: %v", err)
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, g.Config.Width, g.Config.Height))
	var shots []*image.NRGBA
	var starts []int
	ms := 0
	for i, p := range g.Image {
		if g.Disposal[i] != gif.DisposalNone {
			t.Fatalf("frame %d disposal = %d, want none", i, g.Disposal[i])
		}
		draw.Draw(canvas, p.Bounds(), p, p.Bounds().Min, draw.Over)
		c := image.NewNRGBA(canvas.Rect)
		copy(c.Pix, canvas.Pix)
		shots = append(shots, c)
		starts = append(starts, ms)
		ms += g.Delay[i] * 10
	}
	return g, shots, starts
}

// contentErr is the largest per-channel difference between step and where
// the flow placed it in frame, and how many pixels differ by more than 8.
func contentErr(frame, step *image.NRGBA) (maxErr, over int) {
	ox := (frame.Rect.Dx() - step.Rect.Dx()) / 2
	for y := 0; y < step.Rect.Dy(); y++ {
		for x := 0; x < step.Rect.Dx(); x++ {
			a := step.NRGBAAt(x, y)
			b := frame.NRGBAAt(ox+x, flowBandH+y)
			e := max(absDiff(a.R, b.R), absDiff(a.G, b.G), absDiff(a.B, b.B))
			maxErr = max(maxErr, e)
			if e > 8 {
				over++
			}
		}
	}
	return maxErr, over
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func labels(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "Step " + string(rune('1'+i))
	}
	return out
}

func TestLayoutFlowSizesToTheLargestStep(t *testing.T) {
	steps := []image.Image{
		image.NewNRGBA(image.Rect(0, 0, 900, 300)),
		image.NewNRGBA(image.Rect(0, 0, 1200, 200)),
		image.NewNRGBA(image.Rect(0, 0, 700, 450)),
	}
	lay := LayoutFlow(steps)
	if lay.Width != 1200 || lay.Height != flowBandH+450 || lay.BandH != flowBandH {
		t.Errorf("layout = %+v, want 1200x%d with a %dpx band", lay, flowBandH+450, flowBandH)
	}
}

// A narrower step sits centred under the band, top-aligned, byte for byte;
// the canvas around it is the theme's chrome colour.
func TestFlowPlacesStepsPixelExact(t *testing.T) {
	ui := DefaultTheme.UI
	wide := flatStep(400, 120, color.NRGBA{30, 30, 30, 255}, color.NRGBA{200, 60, 60, 255})
	narrow := flatStep(250, 80, color.NRGBA{240, 240, 240, 255}, color.NRGBA{20, 90, 200, 255})
	f, err := newFlow(&FlowConfig{Steps: []image.Image{wide, narrow}, Labels: labels(2), Theme: DefaultTheme})
	if err != nil {
		t.Fatal(err)
	}
	fr := f.frame(1, f.content[1])
	if m, _ := contentErr(fr, narrow); m != 0 {
		t.Errorf("step 2 drawn with error %d, want exact", m)
	}
	ox := (400 - 250) / 2
	for _, p := range []image.Point{{ox - 1, flowBandH}, {ox + 250, flowBandH}, {ox, flowBandH + 80}, {0, fr.Rect.Max.Y - 1}} {
		if got := fr.NRGBAAt(p.X, p.Y); got != ui.ChromeBg {
			t.Errorf("canvas at %v = %v, want ChromeBg %v", p, got, ui.ChromeBg)
		}
	}
}

// Steps with 256 colours or fewer decode exactly in every hold frame — the
// whole hold, progress ticks included, not just its first frame.
func TestRenderFlowHoldFramesAreExact(t *testing.T) {
	steps := []*image.NRGBA{
		flatStep(320, 100, color.NRGBA{30, 30, 30, 255}, color.NRGBA{220, 80, 80, 255}, color.NRGBA{90, 200, 90, 255}),
		flatStep(320, 140, color.NRGBA{250, 250, 250, 255}, color.NRGBA{10, 10, 10, 255}),
		flatStep(200, 90, color.NRGBA{0, 0, 0, 255}, color.NRGBA{255, 255, 0, 255}),
	}
	for _, tr := range []Transition{TransitionFade, TransitionSlide, TransitionNone} {
		g, err := RenderFlow(&FlowConfig{
			Steps: []image.Image{steps[0], steps[1], steps[2]}, Labels: labels(3), Theme: DefaultTheme,
			Transition: tr, HoldMS: 600, LastHoldMS: 1200,
		})
		if err != nil {
			t.Fatal(err)
		}
		_, shots, _ := playback(t, g.Data)
		holds := 0
		for _, s := range shots {
			// A frame is a hold of step i when the content area equals it.
			for _, st := range steps {
				if m, _ := contentErr(s, st); m == 0 {
					holds++
					break
				}
			}
		}
		// 600ms holds tick every 60ms: 10 frames each, 20 for the last.
		if holds != 40 {
			t.Errorf("%s: %d frames show a step exactly, want 40", tr, holds)
		}
	}
}

// A capture with thousands of colours goes through the histogram palette.
// The bound is what the quantizer promises: a pixel whose 5-5-5 bucket kept
// its own palette entry is at most 7 levels off, and on a real capture
// practically every pixel is in such a bucket.
func TestRenderFlowFidelityOnARealCapture(t *testing.T) {
	a := codeStep(t)
	b := flatStep(a.Rect.Dx(), 200, color.NRGBA{40, 40, 40, 255}, color.NRGBA{200, 200, 200, 255})
	if _, ok := exactPalette(a, 256); ok {
		t.Fatal("the code step fits 256 colours; it does not exercise the histogram path")
	}
	g, err := RenderFlow(&FlowConfig{
		Steps: []image.Image{a, b}, Labels: labels(2), Theme: DefaultTheme,
		Transition: TransitionFade, HoldMS: 300, LastHoldMS: 300, Loop: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, shots, _ := playback(t, g.Data)
	m, over := contentErr(shots[0], a)
	px := a.Rect.Dx() * a.Rect.Dy()
	if m > 16 || over*1000 > px {
		t.Errorf("hold frame of a real capture: max error %d, %d of %d pixels over 8", m, over, px)
	}
}

// The bucket bound itself: every colour of a frame whose bucket's majority
// colour is in the palette maps within 7 levels per channel.
func TestQuantizeBucketBound(t *testing.T) {
	img := codeStep(t)
	p := quantize(img)
	var h histogram
	h.add(img)
	inPal := map[uint32]bool{}
	for _, c := range p.Palette {
		n := c.(color.NRGBA)
		inPal[rgbKey(n.R, n.G, n.B)] = true
	}
	b := img.Rect
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			s := img.NRGBAAt(x, y)
			if !inPal[h.cand[bucket(s.R, s.G, s.B)]] {
				continue
			}
			q := p.Palette[p.ColorIndexAt(x, y)].(color.NRGBA)
			if e := max(absDiff(s.R, q.R), absDiff(s.G, q.G), absDiff(s.B, q.B)); e > 7 {
				t.Fatalf("pixel %v at (%d,%d) mapped to %v, %d levels off", s, x, y, q, e)
			}
		}
	}
}

// Progress ticks are strips of the track, not frames: each one after a hold
// frame is a sub-rectangle of the track rows.
func TestRenderFlowProgressTicksAreStrips(t *testing.T) {
	steps := []image.Image{flatStep(300, 80, color.NRGBA{30, 30, 30, 255}), flatStep(300, 80, color.NRGBA{60, 60, 60, 255})}
	g, err := RenderFlow(&FlowConfig{Steps: steps, Labels: labels(2), Theme: DefaultTheme, Transition: TransitionNone, HoldMS: 600, LastHoldMS: 600, Loop: 1})
	if err != nil {
		t.Fatal(err)
	}
	dec, _, _ := playback(t, g.Data)
	full := image.Rect(0, 0, 300, flowBandH+80)
	track := image.Rect(0, flowBandH-flowTrackH, 300, flowBandH)
	keys, strips := 0, 0
	for i, p := range dec.Image {
		r := p.Bounds()
		switch {
		case r == full:
			keys++
		case r.In(track) && r.Dy() == flowTrackH:
			strips++
		default:
			t.Errorf("frame %d covers %v: neither a hold frame nor a track strip", i, r)
		}
	}
	if keys != 2 || strips != 18 {
		t.Errorf("%d hold frames and %d strips, want 2 and 18", keys, strips)
	}
}

// Frame counts and timing: a hold lasts what was asked, transitions add
// their frames, and looping forever adds the walk back to the first step.
func TestRenderFlowTiming(t *testing.T) {
	steps := []image.Image{
		flatStep(300, 80, color.NRGBA{30, 30, 30, 255}, color.NRGBA{200, 0, 0, 255}),
		flatStep(300, 80, color.NRGBA{60, 60, 60, 255}, color.NRGBA{0, 200, 0, 255}),
		flatStep(300, 80, color.NRGBA{90, 90, 90, 255}, color.NRGBA{0, 0, 200, 255}),
	}
	for _, tc := range []struct {
		tr         Transition
		loop       int
		frames, ms int
		loopCount  int
	}{
		// 3 holds of 1000/1000/2000ms at 60ms ticks: 17+17+33 frames.
		{TransitionNone, 1, 67, 4000, -1},
		// + two fades of 7 drawn frames, 40ms each.
		{TransitionFade, 2, 67 + 14, 4000 + 2*280, 1},
		// + the walk back: three slides of 11 frames.
		{TransitionSlide, 0, 67 + 33, 4000 + 3*440, 0},
	} {
		g, err := RenderFlow(&FlowConfig{Steps: steps, Labels: labels(3), Theme: DefaultTheme,
			Transition: tc.tr, HoldMS: 1000, LastHoldMS: 2000, Loop: tc.loop})
		if err != nil {
			t.Fatal(err)
		}
		dec, _, _ := playback(t, g.Data)
		total := 0
		for i, d := range dec.Delay {
			if d < 2 {
				t.Errorf("%s: frame %d delay %dcs; browsers stretch anything under 2cs", tc.tr, i, d)
			}
			total += d * 10
		}
		if len(dec.Image) != tc.frames || g.Frames != tc.frames {
			t.Errorf("%s: %d frames (reported %d), want %d", tc.tr, len(dec.Image), g.Frames, tc.frames)
		}
		if total != tc.ms || g.DurationMS != tc.ms {
			t.Errorf("%s: %dms (reported %d), want %d", tc.tr, total, g.DurationMS, tc.ms)
		}
		if dec.LoopCount != tc.loopCount {
			t.Errorf("%s loop %d: LoopCount %d, want %d", tc.tr, tc.loop, dec.LoopCount, tc.loopCount)
		}
	}
}

// Identical consecutive frames merge into one longer frame instead of
// costing a frame each.
func TestFrameSinkMergesIdenticalFrames(t *testing.T) {
	s := newFrameSink(10, 10)
	img := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	s.full(img, 100)
	s.full(img, 50)
	s.full(img, 30)
	if len(s.rects) != 1 || s.delays[0] != 180 {
		t.Errorf("%d frames, first %vms; want one frame of 180ms", len(s.rects), s.delays)
	}
	g, err := s.encode(0)
	if err != nil {
		t.Fatal(err)
	}
	if g.Frames != 1 || g.DurationMS != 180 {
		t.Errorf("encoded %d frames / %dms, want 1 / 180", g.Frames, g.DurationMS)
	}
}

func TestCentisecondsDoNotDrift(t *testing.T) {
	ms := make([]float64, 40)
	for i := range ms {
		ms[i] = 62.5
	}
	cs := centiseconds(ms)
	sum := 0
	for _, c := range cs {
		sum += c
		if c != 6 && c != 7 {
			t.Errorf("delay %dcs, want 6 or 7", c)
		}
	}
	if sum != 250 {
		t.Errorf("40 x 62.5ms = %dcs, want 250", sum)
	}
	if got := centiseconds([]float64{5, 5, 5}); got[0] < 2 || got[1] < 2 || got[2] < 2 {
		t.Errorf("sub-20ms delays not raised to 2cs: %v", got)
	}
}

func TestLoopCount(t *testing.T) {
	for plays, want := range map[int]int{0: 0, 1: -1, 2: 1, 5: 4} {
		if got := loopCount(plays); got != want {
			t.Errorf("loopCount(%d) = %d, want %d", plays, got, want)
		}
	}
}

func TestDiffRect(t *testing.T) {
	a := image.NewNRGBA(image.Rect(0, 0, 20, 10))
	b := image.NewNRGBA(a.Rect)
	if r := diffRect(a, b, a.Rect); !r.Empty() {
		t.Errorf("identical images differ in %v", r)
	}
	b.SetNRGBA(3, 2, color.NRGBA{1, 0, 0, 0})
	b.SetNRGBA(15, 7, color.NRGBA{0, 0, 1, 0})
	if r := diffRect(a, b, a.Rect); r != image.Rect(3, 2, 16, 8) {
		t.Errorf("diffRect = %v, want (3,2)-(16,8)", r)
	}
}

func TestQuantizeExactUnder256Colours(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for i := 0; i < 256; i++ {
		img.SetNRGBA(i%16, i/16, color.NRGBA{uint8(i), uint8(255 - i), uint8(i * 7), 255})
	}
	p := quantize(img)
	for i := 0; i < 256; i++ {
		want := img.NRGBAAt(i%16, i/16)
		if got := p.Palette[p.ColorIndexAt(i%16, i/16)].(color.NRGBA); got != want {
			t.Fatalf("pixel %d = %v, want %v", i, got, want)
		}
	}
}

func TestLayoutStepper(t *testing.T) {
	m, err := metricsFor()
	if err != nil {
		t.Fatal(err)
	}
	l := layoutStepper(m, []string{"Request", "Response", "Effect"}, 1400)
	if len(l.cx) != 3 || len(l.conn) != 2 {
		t.Fatalf("layout has %d circles and %d connectors", len(l.cx), len(l.conn))
	}
	for j, c := range l.conn {
		if c[0] <= l.labelX[j] || c[1] >= l.cx[j+1]-flowCircleR {
			t.Errorf("connector %d %v overlaps its neighbours", j, c)
		}
		if w := c[1] - c[0]; w < flowMinConn || w > flowMaxConn {
			t.Errorf("connector %d is %dpx, want %d..%d", j, w, flowMinConn, flowMaxConn)
		}
	}
	// The group is centred.
	left := l.cx[0] - flowCircleR
	right := l.labelX[2] + textWidth(m.uiFace, "Effect") + 1
	if d := left - (1400 - right); d < -2 || d > 2 {
		t.Errorf("group spans %d..%d of 1400, off centre by %d", left, right, d)
	}

	// A narrow band shortens labels instead of overlapping them.
	long := []string{"Request with the stolen token", "Response leaking the users", "Effect on the admin panel"}
	l = layoutStepper(m, long, 700)
	for j, s := range l.labels {
		if s == long[j] || !strings.HasSuffix(s, "…") {
			t.Errorf("label %d = %q, want an ellipsized form", j, s)
		}
		if j < 2 && l.labelX[j]+textWidth(m.uiFace, s) > l.conn[j][0] {
			t.Errorf("label %d runs into connector %d", j, j)
		}
	}
}

func TestNewFlowRefuses(t *testing.T) {
	one := []image.Image{flatStep(100, 50, color.NRGBA{0, 0, 0, 255})}
	if _, err := newFlow(&FlowConfig{Steps: one, Labels: labels(1)}); err == nil {
		t.Error("a one-step flow was accepted")
	}
	tall := image.NewNRGBA(image.Rect(0, 0, 10, MaxImageSide))
	two := []image.Image{tall, tall}
	if _, err := newFlow(&FlowConfig{Steps: two, Labels: labels(2)}); err == nil {
		t.Error("a canvas past MaxImageSide was accepted")
	}
}

// Two pinned surfaces a few levels apart share a bucket; past 256 colours
// each still maps to itself, so clearing text on one never leaves its
// shape in the other's shade. A pin the frame lacks takes no entry.
func TestQuantizeKeepsSurfaces(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 400, 200))
	pane, card := color.NRGBA{0x1e, 0x1e, 0x1e, 0xff}, color.NRGBA{0x1b, 0x1b, 0x1b, 0xff}
	if bucket(pane.R, pane.G, pane.B) != bucket(card.R, card.G, card.B) {
		t.Fatal("the surfaces must share a bucket")
	}
	fillRect(img, image.Rect(0, 0, 400, 120), pane)
	fillRect(img, image.Rect(0, 120, 400, 200), card)
	for i := range 2000 { // a gradient strip: far more than 256 colours
		img.SetNRGBA(i%400, 40+i/400, color.NRGBA{uint8(i * 7), uint8(i * 13 >> 2), uint8(i >> 3), 0xff})
	}
	pins := map[uint32]bool{rgbKey(pane.R, pane.G, pane.B): true, rgbKey(card.R, card.G, card.B): true, rgbKey(1, 2, 3): true}
	if got := present(img, pins); len(got) != 2 {
		t.Errorf("present = %v, want the two surfaces", got)
	}
	p := quantizePinned(img, pins)
	for _, pt := range []image.Point{{10, 10}, {10, 150}} {
		want := img.NRGBAAt(pt.X, pt.Y)
		if got := p.Palette[p.ColorIndexAt(pt.X, pt.Y)].(color.NRGBA); got != want {
			t.Errorf("surface at %v quantized to %v, want %v", pt, got, want)
		}
	}
}
