package render

import (
	"bytes"
	"image"
	"testing"
)

// Every step but a window ends up as tall as the tallest, its panes
// reaching the same y; the rows above the repeated one are the render's own, unchanged, and
// the rows added are copies of a padding row.
func TestEvenHeights(t *testing.T) {
	steps := storySteps(t)
	orig := make([]*image.NRGBA, len(steps))
	h := 0
	for i, s := range steps {
		orig[i] = s.Final
		h = max(h, s.Final.Rect.Dy())
	}
	steps[0].Card = true // a card counts with its margin
	EvenHeights(steps)
	grown, windows := 0, 0
	for i, s := range steps {
		want := h
		if s.Card {
			want = h - 2*cardMargin
		}
		if want < orig[i].Rect.Dy() {
			want = orig[i].Rect.Dy()
		}
		if y := padRow(s.Geo, []*image.NRGBA{orig[i]}); !s.Card && y >= 0 && flatRow(orig[i], y) && !inPanel(s.Geo, y) {
			// A window keeps its height: the story centres it.
			want = orig[i].Rect.Dy()
			windows++
		}
		if s.Final.Rect.Dy() != want || s.NoMarks.Rect != s.Final.Rect || s.Blank.Rect != s.Final.Rect {
			t.Fatalf("step %d: %v / %v / %v, want height %d", i, s.Final.Rect, s.NoMarks.Rect, s.Blank.Rect, want)
		}
		if d := want - orig[i].Rect.Dy(); d > 0 {
			grown++
			low := 0
			for _, r := range s.Geo.Rows {
				low = max(low, r.Rect.Max.Y)
			}
			row := func(im *image.NRGBA, y int) []byte { return im.Pix[y*im.Stride : (y+1)*im.Stride] }
			for y := 0; y < low; y++ {
				if !bytes.Equal(row(s.Final, y), row(orig[i], y)) {
					t.Fatalf("step %d: row %d changed", i, y)
				}
			}
			for _, p := range s.Geo.Panels {
				if p.Rect.Max.Y != s.Final.Rect.Dy() && p.Rect.Max.Y <= low {
					t.Errorf("step %d: panel %q ends at %d of %d", i, p.Name, p.Rect.Max.Y, s.Final.Rect.Dy())
				}
			}
		}
	}
	if grown+windows < 2 || grown < 1 {
		t.Fatalf("%d steps grew and %d windows kept their height, the fixture has two shorter ones", grown, windows)
	}
}
