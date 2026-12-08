package render

import (
	"image"
	"io"
	"math"

	"golang.org/x/image/draw"
)

// storySink is where a story's frames go: a GIF (frames of any length, the
// changed rectangle only) or a video (whole frames at a fixed rate).
type storySink interface {
	// frame shows img for ms; key asks a GIF to send it whole.
	frame(img *image.NRGBA, ms float64, key bool)
	// extend keeps the last frame on screen ms longer.
	extend(ms float64)
}

// ScaledSize is a w x h canvas at scale (0 or 1 or more: unchanged), never
// under 2 px a side.
func ScaledSize(w, h int, scale float64) (int, int) {
	if scale <= 0 || scale >= 1 {
		return w, h
	}
	return max(2, int(math.Round(float64(w)*scale))), max(2, int(math.Round(float64(h)*scale)))
}

// scaleSink shrinks each frame before it goes on: the pixels shown are
// the composed frame's, resampled, never drawn again.
type scaleSink struct {
	to   storySink
	w, h int
}

func (s scaleSink) frame(img *image.NRGBA, ms float64, key bool) {
	out := image.NewNRGBA(image.Rect(0, 0, s.w, s.h))
	draw.CatmullRom.Scale(out, out.Rect, img, img.Rect, draw.Src, nil)
	s.to.frame(out, ms, key)
}

func (s scaleSink) extend(ms float64) { s.to.extend(ms) }

// gifSink plays a story into a frameSink.
type gifSink struct{ s *frameSink }

func (g gifSink) frame(img *image.NRGBA, ms float64, key bool) {
	if key {
		g.s.keyCopy(img, ms)
	} else {
		g.s.delta(img, ms)
	}
}

func (g gifSink) extend(ms float64) {
	if n := len(g.s.delays); n > 0 {
		g.s.delays[n-1] += ms
	}
}

// videoSink samples the story at a fixed rate and writes each sample as raw
// RGBA, padded to even dimensions (yuv420p halves the chroma planes). A frame
// that stays on screen is written again for every sample it covers, so the
// encoder sees a constant frame rate.
type videoSink struct {
	w          io.Writer
	fps        float64
	W, H       int    // padded size
	cur        []byte // the frame on screen, padded
	have       bool
	clock      float64 // ms: where the frame on screen ends
	n          int     // samples written
	err        error
	discard    bool // dry run: count samples, write nothing
	srcW, srcH int
}

func newVideoSink(w io.Writer, width, height int, fps float64) *videoSink {
	W, H := width+width%2, height+height%2
	return &videoSink{w: w, fps: fps, W: W, H: H, cur: make([]byte, W*H*4), srcW: width, srcH: height, discard: w == nil}
}

func (v *videoSink) frame(img *image.NRGBA, ms float64, _ bool) {
	v.flush(v.clock)
	// Copy img into the padded frame; the padding repeats the last column
	// and row, so it reads as the canvas edge.
	if v.W == v.srcW && v.H == v.srcH && img.Stride == v.W*4 {
		copy(v.cur, img.Pix)
		v.have = true
		v.clock += ms
		return
	}
	for y := 0; y < v.H; y++ {
		sy := min(y, v.srcH-1)
		row := v.cur[y*v.W*4 : (y+1)*v.W*4]
		copy(row, img.Pix[img.PixOffset(0, sy):img.PixOffset(v.srcW, sy)])
		if v.W > v.srcW {
			copy(row[v.srcW*4:], row[(v.srcW-1)*4:v.srcW*4])
		}
	}
	v.have = true
	v.clock += ms
}

func (v *videoSink) extend(ms float64) { v.clock += ms }

// flush writes the frame on screen for every sample that starts before t.
func (v *videoSink) flush(t float64) {
	if !v.have {
		return
	}
	for float64(v.n)*1000/v.fps < t-1e-6 {
		if v.err == nil && !v.discard {
			_, v.err = v.w.Write(v.cur)
		}
		v.n++
	}
}

// close writes the samples the last frame covers; a story is at least one
// sample long.
func (v *videoSink) close() error {
	v.flush(v.clock)
	if v.n == 0 && v.have {
		v.flush(1000 / v.fps)
	}
	return v.err
}

// StoryVideo is a story written as raw frames at a fixed rate.
type StoryVideo struct {
	Width, Height int // padded to even
	FPS           float64
	Frames        int
	DurationMS    int
	Steps         []StepTiming
	Keyframes     []Keyframe
}

// Keyframe is a settled moment of a story, one per stage and per card: a
// frame of the video itself, at the canvas's size.
type Keyframe struct {
	// Name is the file's stem: "paso1-peticion" ("step1-request" in
	// English), the stage's number in the flow and its label; "intro" or
	// "outro" for a card.
	Name  string
	Step  int    // -1 for a card
	Stage int    // the stage in the flow, from 0; -1 for a card
	Beats []int  // the beats spoken in the stage, from 0
	Card  string // "intro" or "outro" for a card
	AtMS  int
	Image *image.NRGBA
}

// VideoStart is called once the size of the video is known; it returns
// where the raw RGBA frames go (nil writes nothing: a dry run).
type VideoStart func(width, height int, fps float64) (io.Writer, error)

// RenderStoryVideo plays a story at cfg.FPS (30 when unset) and writes each
// frame as raw RGBA, width*height*4 bytes, to the writer start returns.
// Motion ticks once per frame, so arrows, typing and fades move smoothly.
func RenderStoryVideo(cfg *StoryConfig, start VideoStart) (*StoryVideo, error) {
	fps := float64(cfg.FPS)
	if fps <= 0 {
		fps = 30
	}
	s, err := newStoryVideo(cfg, fps)
	if err != nil {
		return nil, err
	}
	w, err := start(s.lay.Width+s.lay.Width%2, s.lay.Height+s.lay.Height%2, fps)
	if err != nil {
		return nil, err
	}
	sink := newVideoSink(w, s.lay.Width, s.lay.Height, fps)
	timing, _ := s.run(sink)
	if err := sink.close(); err != nil {
		return nil, err
	}
	return &StoryVideo{
		Width: sink.W, Height: sink.H, FPS: fps, Frames: sink.n,
		DurationMS: int(math.Round(float64(sink.n) * 1000 / fps)),
		Steps:      timing, Keyframes: s.keys,
	}, nil
}
