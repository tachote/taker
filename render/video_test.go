package render

import (
	"bytes"
	"image"
	"io"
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
	beats := 0
	for _, st := range cfg.Steps {
		beats += max(1, len(st.Beats))
	}
	if len(v.Keyframes) != beats || len(g.Keyframes) != beats {
		t.Errorf("keyframes %d / %d, want %d", len(v.Keyframes), len(g.Keyframes), beats)
	}
}
