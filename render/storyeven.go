package render

import (
	"bytes"
	"image"
	"slices"
)

// EvenHeights grows each step shorter than the tallest to its height by
// repeating a row of its bottom padding, as extendDown evens the two panes
// of one render: the panes then end at the same y in every step, and
// nothing jumps when the story moves on. The row repeated is one that
// already repeats below every row, mark and box of the evidence, the same
// in all three renders, so no pixel is made up. A step with no such row
// is left as it is.
func EvenHeights(steps []StoryStep) {
	// A card's render sits inside its margin, as LayoutStory counts it.
	tall := func(s *StoryStep) int {
		if s.Card {
			return s.Final.Rect.Dy() + 2*cardMargin
		}
		return s.Final.Rect.Dy()
	}
	h := 0
	for i := range steps {
		if steps[i].Final != nil {
			h = max(h, tall(&steps[i]))
		}
	}
	for i := range steps {
		s := &steps[i]
		if s.Final == nil || s.Geo == nil || len(s.Geo.Panels) == 0 {
			continue
		}
		d := h - tall(s)
		if d <= 0 {
			continue
		}
		imgs := []*image.NRGBA{s.Final}
		for _, im := range []*image.NRGBA{s.NoMarks, s.Blank} {
			if im != nil {
				if im.Rect != s.Final.Rect {
					imgs = nil
					break
				}
				imgs = append(imgs, im)
			}
		}
		y := padRow(s.Geo, imgs)
		if y < 0 {
			continue
		}
		s.Final = growAt(s.Final, y, d)
		if s.NoMarks != nil {
			s.NoMarks = growAt(s.NoMarks, y, d)
		}
		if s.Blank != nil {
			s.Blank = growAt(s.Blank, y, d)
		}
		g := *s.Geo
		g.Panels = slices.Clone(g.Panels)
		for j := range g.Panels {
			p := &g.Panels[j]
			if p.Rect.Max.Y > y {
				p.Rect.Max.Y += d
			}
			if p.Body.Max.Y > y {
				p.Body.Max.Y += d
			}
		}
		s.Geo = &g
	}
}

// padRow is the lowest row of imgs that equals the row above it in every
// image and lies below all the evidence geo records; -1 if none.
func padRow(geo *Geometry, imgs []*image.NRGBA) int {
	if len(imgs) == 0 {
		return -1
	}
	low := 0
	for _, r := range geo.Rows {
		low = max(low, r.Rect.Max.Y)
	}
	for _, m := range geo.Marks {
		low = max(low, m.Rect.Max.Y)
	}
	for _, r := range geo.Redactions {
		low = max(low, r.Max.Y)
	}
	row := func(im *image.NRGBA, y int) []byte {
		return im.Pix[im.PixOffset(im.Rect.Min.X, y):im.PixOffset(im.Rect.Max.X, y)]
	}
	for y := imgs[0].Rect.Max.Y - 1; y > low; y-- {
		ok := true
		for _, im := range imgs {
			if !bytes.Equal(row(im, y), row(im, y-1)) || !bytes.Equal(row(im, y), row(imgs[0], y)) {
				ok = false
				break
			}
		}
		if ok {
			return y
		}
	}
	return -1
}

// growAt is src with row y repeated d more times.
func growAt(src *image.NRGBA, y, d int) *image.NRGBA {
	b := src.Rect
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()+d))
	at := func(im *image.NRGBA, yy int) int { return im.PixOffset(im.Rect.Min.X, yy) }
	copy(out.Pix, src.Pix[at(src, b.Min.Y):at(src, y+1)])
	line := src.Pix[at(src, y):at(src, y+1)]
	for k := 1; k <= d; k++ {
		copy(out.Pix[(y-b.Min.Y+k)*out.Stride:], line)
	}
	copy(out.Pix[(y-b.Min.Y+1+d)*out.Stride:], src.Pix[at(src, y+1):at(src, b.Max.Y)])
	return out
}
