package render

import (
	"bytes"
	"image"
	"io"
	"math"
	"testing"
)

// The video sink samples at a fixed rate: a frame is written once per
// sample it covers, padded to even dimensions with its edge repeated.
func TestVideoSinkSamples(t *testing.T) {
	var out bytes.Buffer
	v := newVideoSink(&out, 3, 1, 10) // 100 ms a sample
	a := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	b := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	for i := range a.Pix {
		a.Pix[i], b.Pix[i] = 1, 2
	}
	b.Pix[8] = 9
	v.frame(a, 250, true) // samples 0,1,2
	v.extend(50)          // a until 300
	v.frame(b, 100, false)
	if err := v.close(); err != nil {
		t.Fatal(err)
	}
	if v.W != 4 || v.H != 2 || v.n != 4 {
		t.Fatalf("size %dx%d, %d samples", v.W, v.H, v.n)
	}
	frame := 4 * 2 * 4
	if out.Len() != 4*frame {
		t.Fatalf("%d bytes", out.Len())
	}
	last := out.Bytes()[3*frame:]
	if last[0] != 2 || last[8] != 9 || last[12] != 9 || last[16+12] != 9 {
		t.Errorf("last frame % x", last)
	}
	if out.Bytes()[2*frame] != 1 {
		t.Error("sample 2 is not the first frame")
	}
}

// A video plays the same story as the GIF: same steps, same timeline, and
// a key frame per beat.
func TestStoryVideoTimeline(t *testing.T) {
	cfg := &StoryConfig{Steps: storySteps(t), Theme: DefaultTheme, Transition: TransitionFade, Speed: 4, HoldMS: 300, LastHoldMS: 300,
		Loop: 1, Keyframes: true}
	g, err := RenderStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var w, h int
	v, err := RenderStoryVideo(cfg, func(ww, hh int, fps float64) (io.Writer, error) {
		w, h = ww, hh
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if w%2 != 0 || h%2 != 0 || v.Width != w || v.Height != h {
		t.Errorf("size %dx%d / %dx%d", w, h, v.Width, v.Height)
	}
	if len(v.Steps) != len(g.Steps) {
		t.Fatalf("%d steps vs %d", len(v.Steps), len(g.Steps))
	}
	last := g.Steps[len(g.Steps)-1].EndMS
	if d := v.DurationMS - last; d < -40 || d > 40 {
		t.Errorf("video %d ms, story ends at %d ms", v.DurationMS, last)
	}
	stages := 0
	for _, st := range cfg.Steps {
		stages += len(st.stages())
	}
	if len(v.Keyframes) != stages || len(g.Keyframes) != stages {
		t.Errorf("keyframes %d / %d, want %d", len(v.Keyframes), len(g.Keyframes), stages)
	}
}

// The video planner knows its frame rate before it builds the motion
// closures: slow motion at 60fps is sampled frame by frame, while newStory
// keeps the GIF's coarse clocks even when cfg.FPS is set.
func TestVideoMotionStepsUseNativeFPS(t *testing.T) {
	cfg := &StoryConfig{Steps: storySteps(t), Theme: DefaultTheme, Speed: 0.25, FPS: 60}
	gif, err := newStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if gif.fps != 0 || gif.tick != storyTickMS || gif.rippleSteps() != rippleSteps || gif.bandSteps() != arrowSteps {
		t.Fatalf("GIF clocks: fps %g tick %g ripple %d band %d", gif.fps, gif.tick, gif.rippleSteps(), gif.bandSteps())
	}
	v, err := newStoryVideo(cfg, 60)
	if err != nil {
		t.Fatal(err)
	}
	wantRipple := int(math.Round(rippleMS / cfg.Speed / (1000 / 60.0)))
	wantBand := int(math.Round(bandInMS * 2 / cfg.Speed / (1000 / 60.0)))
	if v.rippleSteps() != wantRipple || v.bandSteps() != wantBand || int(v.steps[0].bandN) != wantBand {
		t.Errorf("video steps: ripple %d/%d band %d/%d step %d", v.rippleSteps(), wantRipple, v.bandSteps(), wantBand, v.steps[0].bandN)
	}
	if v.arrowSteps() <= arrowSteps || v.pressSteps() <= pressSteps {
		t.Errorf("arrow %d press %d, want finer than GIF %d/%d", v.arrowSteps(), v.pressSteps(), arrowSteps, pressSteps)
	}
}

// At a native frame rate the split step's band, narration chip and status
// chip still share one clock, including an odd number of band samples.
func TestVideoStepperFollowsNarration(t *testing.T) {
	steps := storySteps(t)
	steps[0].Labels = []string{"Request", "Response"}
	cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 0.75, HoldMS: 200, LastHoldMS: 200}
	s, err := newStoryVideo(cfg, 30)
	if err != nil {
		t.Fatal(err)
	}
	if bs := s.bandSteps(); bs <= arrowSteps || bs%2 == 0 {
		t.Fatalf("band steps %d, want a finer odd count", bs)
	}
	frames, turned := 0, 0
	prevChip := -1
	cfg.observe = func(_ *image.NRGBA, _ *image.Alpha, fi frameInfo) {
		if fi.step != 0 || fi.transition {
			return
		}
		frames++
		if got := int(math.Round(fi.band)); got != fi.chip {
			t.Errorf("band at %.3f (stage %d), narration chip names stage %d", fi.band, got, fi.chip)
		}
		if (fi.chip == 1) != fi.status {
			t.Errorf("chip stage %d with the status shown %v", fi.chip, fi.status)
		}
		if prevChip >= 0 && fi.chip != prevChip {
			turned++
		}
		prevChip = fi.chip
	}
	sink := newVideoSink(nil, s.lay.Width, s.lay.Height, 30)
	s.run(sink)
	if err := sink.close(); err != nil {
		t.Fatal(err)
	}
	if frames == 0 || turned != 1 {
		t.Errorf("%d frames, the first step's stage turned %d times, want once", frames, turned)
	}
}

// A typed video caret leaves its solid typing state in a cosine pulse and
// is off in the settled rest a key frame is taken from.
func TestVideoCaretBreathes(t *testing.T) {
	cfg := &StoryConfig{Steps: storySteps(t), Theme: DefaultTheme, Speed: 1}
	s, err := newStoryVideo(cfg, 30)
	if err != nil {
		t.Fatal(err)
	}
	st := s.steps[0]
	b := len(st.Beats) - 1
	typed := st.beatAt[b] + float64(st.chars(b))*1000/(narrCPS*s.speed) + 1
	n := s.narrAt(st, typed)
	if !n.caret || n.caretA != 230 {
		t.Fatalf("just typed: %+v, want a solid caret", n)
	}
	n = s.narrAt(st, typed+caretBlinkMS)
	if !n.caret || n.caretA != 0 {
		t.Fatalf("half a pulse later: %+v, want a transparent caret", n)
	}
	rest := st.calmEnd(b) - s.settleMS(st, b) + 1
	if n = s.narrAt(st, rest); n.caret || n.caretA != 0 {
		t.Errorf("in the settled rest: %+v, want no caret", n)
	}
}
