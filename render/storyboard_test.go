package render

import (
	"image"
	"image/color"
	"testing"
)

// The sheet holds every frame once, in order, inside its margins; a frame
// no wider than a cell is copied as it is.
func TestStoryboard(t *testing.T) {
	bg, edge := color.NRGBA{10, 10, 10, 255}, color.NRGBA{60, 60, 60, 255}
	if Storyboard(nil, bg, edge) != nil {
		t.Fatal("a sheet with no frames")
	}
	var keys []Keyframe
	for i := 0; i < 5; i++ {
		im := image.NewNRGBA(image.Rect(0, 0, 400, 200))
		fillRect(im, im.Rect, color.NRGBA{uint8(40 * (i + 1)), 0, 0, 255})
		keys = append(keys, Keyframe{Image: im})
	}
	b := Storyboard(keys, bg, edge)
	wantW, wantH := 2*boardMargin+2*400+boardGap, 2*boardMargin+3*200+2*boardGap
	if b.Rect.Dx() != wantW || b.Rect.Dy() != wantH {
		t.Fatalf("sheet %v, want %dx%d", b.Rect, wantW, wantH)
	}
	at := func(i int) color.NRGBA {
		x := boardMargin + (i%2)*(400+boardGap) + 200
		if i == 4 {
			x = wantW / 2 // the lone last frame is centred
		}
		return b.NRGBAAt(x, boardMargin+(i/2)*(200+boardGap)+100)
	}
	for i := range keys {
		if got := at(i); got.R != uint8(40*(i+1)) {
			t.Errorf("frame %d: %v", i, got)
		}
	}
	if b.NRGBAAt(2, 2) != bg {
		t.Error("the margin is not the background")
	}
	wide := image.NewNRGBA(image.Rect(0, 0, 2400, 1000))
	if s := Storyboard([]Keyframe{{Image: wide}}, bg, edge); s.Rect.Dx() != 2*boardMargin+boardCellW || s.Rect.Dy() != 2*boardMargin+500 {
		t.Errorf("a wide frame's sheet is %v", s.Rect)
	}
}
