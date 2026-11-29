package render

import (
	"image"
	"math"
	"strings"

	"golang.org/x/image/draw"
)

// A morph is the walk from one version of a piece of code to the next:
// the lines both versions have slide to their new places, the lines that
// went fade out and the new ones fade in. Nothing is drawn: every row is
// a row of one of the two renders, moved or blended, and the frames it
// plays in are transition frames, never a key frame.

// morphRow is one row of the walk, in frame coordinates below the band.
type morphRow struct {
	from, to image.Rectangle // empty from: a new row; empty to: one that went
	src      *image.NRGBA    // the render the row's pixels come from
	srcRect  image.Rectangle
}

// morphs reports whether the walk from sa to sb is a morph: sb asks for
// it, and both are code panes shown at the area's own scale.
func (s *story) morphs(sa, sb *storyStep, dir int) bool {
	if sa == nil || sb == nil || dir <= 0 || !sb.Morph || sb.idx != sa.idx+1 || s.cfg.Transition != TransitionFade {
		return false
	}
	ok := func(st *storyStep) bool {
		return st.Geo != nil && st.Blank != nil && st.NoMarks != nil && len(st.Geo.Panels) == 1 &&
			st.Animate != AnimNone && st.fit.z <= 1 && sameRect(st.Final, st.NoMarks, st.Blank)
	}
	return ok(sa) && ok(sb)
}

// morphRows pairs the rows of the two steps by their text, longest common
// run first (the lines a diff would call unchanged).
func morphRows(sa, sb *storyStep) []morphRow {
	rows := func(st *storyStep) (idx []int, text []string) {
		for i, r := range st.Geo.Rows {
			if !r.Gap {
				idx = append(idx, i)
				text = append(text, strings.TrimRight(r.Text, " "))
			}
		}
		return
	}
	ia, ta := rows(sa)
	ib, tb := rows(sb)
	// lcs[i][j]: the longest common run of ta[i:] and tb[j:].
	lcs := make([][]int, len(ta)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(tb)+1)
	}
	for i := len(ta) - 1; i >= 0; i-- {
		for j := len(tb) - 1; j >= 0; j-- {
			switch {
			case ta[i] == tb[j] && strings.TrimSpace(ta[i]) != "":
				lcs[i][j] = lcs[i+1][j+1] + 1
			default:
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	at := func(st *storyStep, k int) image.Rectangle { return st.Geo.Rows[k].Rect.Add(st.off()) }
	var out []morphRow
	i, j := 0, 0
	for i < len(ta) || j < len(tb) {
		switch {
		case i < len(ta) && j < len(tb) && ta[i] == tb[j] && strings.TrimSpace(ta[i]) != "" && lcs[i][j] == lcs[i+1][j+1]+1:
			out = append(out, morphRow{from: at(sa, ia[i]), to: at(sb, ib[j]), src: sb.NoMarks, srcRect: sb.Geo.Rows[ib[j]].Rect})
			i, j = i+1, j+1
		case j < len(tb) && (i == len(ta) || lcs[i][j+1] >= lcs[i+1][j]):
			out = append(out, morphRow{to: at(sb, ib[j]), src: sb.NoMarks, srcRect: sb.Geo.Rows[ib[j]].Rect})
			j++
		default:
			out = append(out, morphRow{from: at(sa, ia[i]), src: sa.Final, srcRect: sa.Geo.Rows[ia[i]].Rect})
			i++
		}
	}
	return out
}

// blankRows is frame with every row of st replaced by its empty self (the
// Blank render's row): the surface the rows of a morph move over.
func (s *story) blankRows(frame *image.NRGBA, st *storyStep) *image.NRGBA {
	out := cloneNRGBA(frame)
	d := st.off().Add(image.Pt(0, flowBandH))
	for _, r := range st.Geo.Rows {
		if !r.Gap {
			blit(out, st.Blank, r.Rect, d)
		}
	}
	return out
}

// drawMorph lays the rows of the walk on fr at u (0..1): the rows that go
// leave first, the rows that stay travel, the new rows come last.
func (s *story) drawMorph(fr *image.NRGBA, sa, sb *storyStep, rows []morphRow, u float64) {
	move := easeInOutCubic(clamp01((u - 0.15) / 0.6))
	out := 1 - clamp01(u/0.3)
	in := clamp01((u - 0.7) / 0.3)
	area := image.Rect(0, flowBandH, s.lay.Width, flowBandH+s.lay.ContentH)
	// One window, growing from the old one's place and size to the new
	// one's: the new pane, empty of rows, scaled into the rectangle
	// between the two. Two windows cross-fading in different places read
	// as a double exposure.
	fillRect(fr, area, s.ui.ChromeBg)
	ra, rb := sa.Final.Rect.Add(sa.off()), sb.Final.Rect.Add(sb.off())
	lerp := func(a, b int) int { return int(math.Round(float64(a) + float64(b-a)*move)) }
	win := image.Rect(lerp(ra.Min.X, rb.Min.X), lerp(ra.Min.Y, rb.Min.Y), lerp(ra.Max.X, rb.Max.X), lerp(ra.Max.Y, rb.Max.Y)).Add(image.Pt(0, flowBandH))
	if win == rb.Add(image.Pt(0, flowBandH)) {
		blit(fr, sb.Blank, sb.Blank.Rect, sb.off().Add(image.Pt(0, flowBandH)))
	} else {
		draw.CatmullRom.Scale(fr, win.Intersect(area), sb.Blank, sb.Blank.Rect, draw.Src, nil)
	}
	// The rows stay inside the window as it grows.
	area = area.Intersect(win)
	for _, r := range rows {
		switch {
		case r.from.Empty():
			blendRow(fr, r.src, r.srcRect, r.to.Min.Add(image.Pt(0, flowBandH)), in, area)
		case r.to.Empty():
			blendRow(fr, r.src, r.srcRect, r.from.Min.Add(image.Pt(0, flowBandH)), out, area)
		}
	}
	// The rows that stay go on top: a moving line is never under a ghost.
	for _, r := range rows {
		if r.from.Empty() || r.to.Empty() {
			continue
		}
		x := float64(r.from.Min.X) + float64(r.to.Min.X-r.from.Min.X)*move
		y := float64(r.from.Min.Y) + float64(r.to.Min.Y-r.from.Min.Y)*move
		blendRow(fr, r.src, r.srcRect, image.Pt(int(math.Round(x)), int(math.Round(y))+flowBandH), 1, area)
	}
}

// blendRow blends rect of src into dst with its corner at p, at alpha,
// inside clip.
func blendRow(dst, src *image.NRGBA, rect image.Rectangle, p image.Point, alpha float64, clip image.Rectangle) {
	if alpha <= 0 {
		return
	}
	rect = rect.Intersect(src.Rect)
	clip = clip.Intersect(dst.Rect)
	for y := 0; y < rect.Dy(); y++ {
		dy := p.Y + y
		if dy < clip.Min.Y || dy >= clip.Max.Y {
			continue
		}
		for x := 0; x < rect.Dx(); x++ {
			dx := p.X + x
			if dx < clip.Min.X || dx >= clip.Max.X {
				continue
			}
			c := src.NRGBAAt(rect.Min.X+x, rect.Min.Y+y)
			if alpha >= 1 {
				dst.SetNRGBA(dx, dy, c)
			} else {
				dst.SetNRGBA(dx, dy, mix(dst.NRGBAAt(dx, dy), c, alpha))
			}
		}
	}
}
