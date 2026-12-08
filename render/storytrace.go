package render

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"unicode/utf8"
)

// A trace walks a code step the way a paused debugger steps: beats with a
// Line are stops. The execution pointer rests in the free surface beside the
// line, a band lies behind the line's text, the stop's watch values sit in a
// pill after the line, and the stops passed keep a dot and their (muted)
// values, so the path reads at a glance. The camera of a zooming run follows
// the pointer: in on the first stop, a pan only when the next line leaves
// the view, out after the last. All of it is chrome: the band tints only the
// pixels where the evidence draws nothing (Final equals Blank), the pointer
// and the pills sit only where the evidence is free, and the values are
// narration the author wrote, scrubbed like it.

// TraceVar is one watch value of a trace stop, already scrubbed: a
// redacted span is RedactRune, its TagRune after it. Taint holds rune
// ranges [from, to) of Value drawn in the marks' colour (the input the
// trace follows).
type TraceVar struct {
	Name, Value string
	Taint       [][2]int
}

const (
	traceLandMS    = 120.0 // the pointer rests before the values and the words come
	tracePillMS    = 180.0 // the values fade in
	traceSilentMS  = 650.0 // the least a silent stop is held
	traceFadeMS    = 260.0 // the trace leaves before its stage settles
	traceArrowW    = 26    // the pointer's size
	traceArrowH    = 22
	traceArrowGap  = 8 // between the pointer and what it points at
	traceDotR      = 3.5
	tracePastA     = 0.5 // a stop passed keeps its values this strong
	traceKeepPills = 3   // values of the stops passed that stay
	tracePillGap   = 28  // between a line's last character and its values
	tracePillPadX  = 12
	traceVarSep    = "   "
	traceBarW      = 4 // the bar that stands for the pointer in a pane with no room beside it
)

// traceStop is one stop of a step's trace, in step coordinates.
type traceStop struct {
	beat, line int
	panel      int // the pane the line is in
	prev       int // the stop before's beat, -1 for the first
	rows       []int
	band       image.Rectangle // the line's rows across its pane
	ink        image.Rectangle // the pane's edge to the line's last character
	travel     float64         // ms the pointer takes to get here, at speed 1
	pill       image.Rectangle // empty: no values, or no room for them
	cur, past  *image.NRGBA    // the pill as the stop's own, and once passed
	watch      *image.NRGBA    // the watch panel at this stop, nil for none
}

// traceColours are the pointer's and the band's: a paused debugger's yellow.
func (s *story) traceColours() (arrow, band color.NRGBA, bandA float64) {
	if luminance(s.ui.Bg) > 0.4 {
		return rgb(0xc8, 0x96, 0x00), rgb(0xff, 0xee, 0x58), 0.42
	}
	return rgb(0xff, 0xcc, 0x00), rgb(0xff, 0xe0, 0x30), 0.17
}

// traceRoom is how much wider than its render a step must be shown for
// the trace's pointer to sit left of the window: 0 for a step with no stop.
func traceRoom(st *StoryStep) int {
	stops := false
	for _, fx := range st.BeatFX {
		stops = stops || fx.Line > 0
	}
	if !stops || st.Geo == nil || st.Geo.Window.Empty() {
		return 0
	}
	return max(0, traceArrowW+traceArrowGap+18-st.Geo.Window.Min.X)
}

// stopOf is beat b's trace stop, nil when it is not one.
func (st *storyStep) stopOf(b int) *traceStop {
	if st.stops == nil {
		return nil
	}
	return st.stops[b]
}

// TraceLines are the source lines a step shows, as "92-108" ranges, for a
// stop's error to name.
func (g *Geometry) TraceLines() string { return g.TraceLinesIn(0) }

// TraceLinesIn is TraceLines for one pane (from 1; 0 for all).
func (g *Geometry) TraceLinesIn(pane int) string {
	var parts []string
	from, last := 0, 0
	flush := func() {
		if from == 0 {
			return
		}
		if from == last {
			parts = append(parts, fmt.Sprint(from))
		} else {
			parts = append(parts, fmt.Sprintf("%d-%d", from, last))
		}
	}
	for _, r := range g.Rows {
		if r.Gap || r.Continuation || r.Line == 0 || !onPane(r, pane) {
			continue
		}
		if from != 0 && r.Line == last+1 {
			last = r.Line
			continue
		}
		flush()
		from, last = r.Line, r.Line
	}
	flush()
	return strings.Join(parts, ", ")
}

// ShowsLine reports whether the render shows source line n.
func (g *Geometry) ShowsLine(n int) bool { return g.ShowsLineIn(n, 0) }

// ShowsLineIn reports whether pane (from 1; 0 for any) shows line n.
func (g *Geometry) ShowsLineIn(n, pane int) bool {
	for _, r := range g.Rows {
		if !r.Gap && r.Line == n && onPane(r, pane) {
			return true
		}
	}
	return false
}

// onPane reports whether row r is in pane (from 1); pane 0 takes any.
func onPane(r RowGeom, pane int) bool { return pane == 0 || r.Panel == pane-1 }

// arrowOn reports whether stop b gets the pointer: the step has room for
// one, and the stop is in the first pane, which the pointer sits beside.
// A stop in a pane further right gets a bar at the start of its band.
func (st *storyStep) arrowOn(b int) bool {
	stop := st.stops[b]
	return st.hasArrow && stop != nil && stop.panel == 0
}

// layoutTrace finds each stop's line, the pointer's column and the pills.
func (s *story) layoutTrace(st *storyStep) {
	if st.Geo == nil || st.Animate == AnimNone {
		return
	}
	w, h := st.Final.Rect.Dx(), st.Final.Rect.Dy()
	st.barePx = make([]bool, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := st.Final.PixOffset(st.Final.Rect.Min.X+x, st.Final.Rect.Min.Y+y)
			j := st.Blank.PixOffset(st.Blank.Rect.Min.X+x, st.Blank.Rect.Min.Y+y)
			st.barePx[y*w+x] = st.Final.Pix[i] == st.Blank.Pix[j] && st.Final.Pix[i+1] == st.Blank.Pix[j+1] && st.Final.Pix[i+2] == st.Blank.Pix[j+2]
		}
	}
	prev := -1
	for b := range st.Beats {
		n := st.fx(b).Line
		if n <= 0 {
			continue
		}
		stop := &traceStop{beat: b, line: n, prev: prev}
		for i, r := range st.Geo.Rows {
			if r.Gap || r.Line != n || !onPane(r, st.fx(b).Pane) {
				continue
			}
			if len(stop.rows) > 0 && r.Panel != stop.panel {
				continue // the same number in the next pane is another line
			}
			stop.panel = r.Panel
			stop.rows = append(stop.rows, i)
			body := r.Rect
			if r.Panel < len(st.Geo.Panels) {
				body = st.Geo.Panels[r.Panel].Body
			}
			stop.band = stop.band.Union(image.Rect(body.Min.X, r.Rect.Min.Y, body.Max.X, r.Rect.Max.Y))
			x1 := rowInkEnd(r)
			stop.ink = stop.ink.Union(image.Rect(body.Min.X, r.Rect.Min.Y, x1, r.Rect.Max.Y))
		}
		if len(stop.rows) == 0 {
			continue // checked by the caller; a stop off the render is skipped
		}
		if p := st.stops[prev]; p != nil {
			d := math.Abs(float64(stop.band.Min.Y-p.band.Min.Y)) / float64(max(1, p.band.Dy()))
			stop.travel = math.Min(380, 170+14*d)
		}
		if st.stops == nil {
			st.stops = map[int]*traceStop{}
		}
		st.stops[b] = stop
		st.stopBeats = append(st.stopBeats, b)
		prev = b
	}
	if len(st.stops) == 0 {
		return
	}
	// The pointer's column: just left of the window (over its margin, never
	// on it), or the rightmost free one left of the panes.
	occ := s.occupancy(st, zoomView{z: 1})
	off := st.off()
	if w := st.Geo.Window; !w.Empty() {
		tip := w.Min.X - traceArrowGap
		if tip-traceArrowW+off.X >= 2 {
			st.arrowTip, st.hasArrow = tip, true
		}
	}
	x0 := st.Final.Rect.Min.X
	for _, p := range st.Geo.Panels {
		x0 = min(x0, p.Rect.Min.X)
	}
	for tip := x0 - traceArrowGap; !st.hasArrow && tip-traceArrowW+off.X >= 2 && x0-tip < 400; tip-- {
		ok := true
		for _, b := range st.stopBeats {
			if st.stops[b].panel == 0 && !occ.free(st.arrowRect(tip, b).Add(off)) {
				ok = false
				break
			}
		}
		if ok {
			st.arrowTip, st.hasArrow = tip, true
		}
	}
	// The pills, each where the evidence is free and no other pill or
	// the pointer is.
	var taken []image.Rectangle
	for _, b := range st.stopBeats {
		if st.arrowOn(b) {
			taken = append(taken, st.arrowRect(st.arrowTip, b))
		}
	}
	if watches(&st.StoryStep) {
		// The values go in the panel beside the code, whole.
		s.layoutWatch(st)
		s.planTraceCamera(st)
		return
	}
	prevVars := map[string]string{}
	for _, b := range st.stopBeats {
		stop := st.stops[b]
		vars := st.vars(b)
		if len(vars) == 0 {
			continue
		}
		changed := make([]bool, len(vars))
		for i, v := range vars {
			old, seen := prevVars[v.Name]
			changed[i] = !seen || old != v.Value
		}
		for _, v := range vars {
			prevVars[v.Name] = v.Value
		}
		r, cur, past, ok := s.placePill(st, stop, vars, changed, occ, taken)
		if !ok {
			if s.cfg.Warn != nil {
				s.cfg.Warn(fmt.Sprintf("step %d beat %d: no free room beside line %d for its values; the stop shows without them", st.idx+1, b+1, stop.line))
			}
			continue
		}
		stop.pill, stop.cur, stop.past = r, cur, past
		taken = append(taken, r.Inset(-6))
	}
	s.planTraceCamera(st)
}

// vars is beat b's watch values.
func (st *storyStep) vars(b int) []TraceVar {
	if b >= 0 && b < len(st.BeatVars) {
		return st.BeatVars[b]
	}
	return nil
}

// arrowRect is the pointer's box with its tip at x, on beat b's line.
func (st *storyStep) arrowRect(tip, b int) image.Rectangle {
	stop := st.stops[b]
	r := st.Geo.Rows[stop.rows[0]].Rect
	cy := (r.Min.Y + r.Max.Y) / 2
	return image.Rect(tip-traceArrowW, cy-traceArrowH/2, tip+1, cy+traceArrowH/2+1)
}

// placePill finds room for a stop's values: after its line's last
// character, else on the surface right of the step, else shortened after
// the line. ok is false when none fits.
func (s *story) placePill(st *storyStep, stop *traceStop, vars []TraceVar, changed []bool, occ *occupied, taken []image.Rectangle) (image.Rectangle, *image.NRGBA, *image.NRGBA, bool) {
	f := s.fonts.chip
	h := f.ascent + f.descent + 12
	last := st.Geo.Rows[stop.rows[len(stop.rows)-1]]
	cy := (last.Rect.Min.Y + last.Rect.Max.Y) / 2
	h = min(h, last.Rect.Dy()+4)
	inkEnd := stop.ink.Max.X
	body := st.Geo.Panels[last.Panel].Body
	off := st.off()
	free := func(r image.Rectangle) bool {
		if !occ.free(r.Add(off)) {
			return false
		}
		for _, t := range taken {
			if t.Overlaps(r) {
				return false
			}
		}
		return true
	}
	at := func(x, w int) image.Rectangle { return image.Rect(x, cy-h/2, x+w, cy-h/2+h) }
	full := s.pillText(vars, -1)
	w := f.width(plainRunes(full), false) + 2*tracePillPadX
	x := inkEnd + tracePillGap
	try := []image.Rectangle{at(x, w)}
	if r := st.Final.Rect; true {
		try = append(try, at(r.Max.X+tracePillGap/2, w))
	}
	for _, r := range try {
		if r.Max.X <= body.Max.X-highlightPadR || r.Min.X >= st.Final.Rect.Max.X {
			if free(r) {
				cur, past := s.pillSprites(vars, changed, r.Size(), -1)
				return r, cur, past, true
			}
		}
	}
	// fit is the widest free box from x no wider than w and than the
	// pane, at least minW: the values shortened to fit.
	minW := 8*f.runeW('0', false) + 2*tracePillPadX
	step := f.runeW('0', false)
	fit := func(x, w int) (image.Rectangle, bool) {
		for w = min(w, body.Max.X-highlightPadR-x); w >= minW; w -= step {
			if r := at(x, w); free(r) {
				return r, true
			}
		}
		return image.Rectangle{}, false
	}
	pill := func(r image.Rectangle) (image.Rectangle, *image.NRGBA, *image.NRGBA, bool) {
		maxW := -1
		if r.Dx() < w {
			maxW = r.Dx() - 2*tracePillPadX
		}
		cur, past := s.pillSprites(vars, changed, r.Size(), maxW)
		return r, cur, past, true
	}
	// A long line: the row just above or below, after its ink; whole
	// first, then shortened, in its own row too. The row before comes
	// first: the walk runs down the code, so the row after is likely the
	// next stop's.
	first, end := stop.rows[0], stop.rows[len(stop.rows)-1]
	type spot struct{ cy, x int }
	var spots []spot
	for _, i := range []int{first - 1, end + 1, first - 2, end + 2} {
		if i < 0 || i >= len(st.Geo.Rows) || st.Geo.Rows[i].Gap || st.Geo.Rows[i].Panel != last.Panel {
			continue
		}
		row := st.Geo.Rows[i]
		spots = append(spots, spot{(row.Rect.Min.Y + row.Rect.Max.Y) / 2, max(rowInkEnd(row)+tracePillGap, inkStart(st.Geo.Rows[first]))})
	}
	for _, sp := range spots {
		cy = sp.cy
		if r := at(sp.x, w); r.Max.X <= body.Max.X-highlightPadR && free(r) {
			return pill(r)
		}
	}
	cy = (last.Rect.Min.Y + last.Rect.Max.Y) / 2
	if r, ok := fit(x, w); ok {
		return pill(r)
	}
	for _, sp := range spots {
		cy = sp.cy
		if r, ok := fit(sp.x, w); ok {
			return pill(r)
		}
	}
	return image.Rectangle{}, nil, nil, false
}

// rowInkEnd is where a row's last character ends: its text's start when
// it has none.
func rowInkEnd(r RowGeom) int {
	for k := len(r.Ink) - 1; k >= 0; k-- {
		if r.Ink[k] {
			return r.Stops[k]
		}
	}
	return r.TextX
}

// inkStart is where a row's first character starts, so values beside
// another row line up with the code, not the gutter.
func inkStart(r RowGeom) int {
	for k, ink := range r.Ink {
		if ink {
			return r.Stops[k]
		}
	}
	return r.TextX
}

// pillPiece is a run of a pill's text in one colour.
type pillPiece struct {
	text string
	role int8 // 0 name, 1 value, 2 taint, 3 separator
	var_ int
}

// pillText is a stop's values as coloured runs, each value shortened in
// its middle (around its taint, if it has one) until the whole is at most
// maxW wide; maxW < 0 keeps it whole.
func (s *story) pillText(vars []TraceVar, maxW int) []pillPiece {
	f := s.fonts.chip
	// keep[i] is the runes of value i shown, as indices into it; -1 is an
	// ellipsis where runes were cut.
	keep := make([][]int, len(vars))
	vals := make([][]rune, len(vars))
	for i, v := range vars {
		vals[i] = []rune(v.Value)
		keep[i] = shortenValue(vals[i], v.Taint, len(vals[i]))
	}
	build := func() []pillPiece {
		var out []pillPiece
		for i, v := range vars {
			if i > 0 {
				out = append(out, pillPiece{text: traceVarSep, role: 3, var_: i})
			}
			out = append(out, pillPiece{text: v.Name + " = ", role: 0, var_: i})
			taint := taintMask(v, len(vals[i]))
			var run []rune
			role := int8(-1)
			flush := func() {
				if len(run) > 0 {
					out = append(out, pillPiece{text: string(run), role: role, var_: i})
				}
				run = nil
			}
			for _, k := range keep[i] {
				r, ro := ellipsis, int8(1)
				if k >= 0 {
					r = vals[i][k]
					if taint[k] {
						ro = 2
					}
				}
				if ro != role {
					flush()
					role = ro
				}
				run = append(run, r)
			}
			flush()
		}
		return out
	}
	if maxW < 0 {
		return build()
	}
	for {
		p := build()
		if f.width(plainRunes(p), false) <= maxW {
			return p
		}
		// One rune less of the longest value shown.
		li := -1
		for i := range keep {
			if li < 0 || len(keep[i]) > len(keep[li]) {
				li = i
			}
		}
		if li < 0 || len(keep[li]) <= 4 {
			return p
		}
		keep[li] = shortenValue(vals[li], vars[li].Taint, len(keep[li])-1)
	}
}

// ellipsis marks where a shortened value was cut.
const ellipsis = '…'

// traceTaintCtx is how many runes around the taint a shortened value keeps
// before its head and tail.
const traceTaintCtx = 4

// shortenValue picks the runes of v shown in n runes, an ellipsis counted
// for each cut: the taint first (the input the trace follows must stay in
// view), a little around it, then the value's head and tail, so a value
// reads "SELECT … = 'x'OR'1'='1' … NULL". A taint longer than the room
// keeps its start. Without a taint, the head and the tail. A box is never shown without its tag, nor a tag without its
// box. The result indexes v; -1 is an ellipsis.
func shortenValue(v []rune, taint [][2]int, n int) []int {
	L := len(v)
	all := make([]int, L)
	for i := range all {
		all[i] = i
	}
	if n >= L {
		return all
	}
	in := taintMask(TraceVar{Taint: taint}, L)
	var order []int
	lo, hi := L, 0
	for i, t := range in {
		if t {
			order = append(order, i)
			lo, hi = min(lo, i), max(hi, i+1)
		}
	}
	tainted := len(order)
	if tainted > 0 {
		for d := 1; d <= traceTaintCtx; d++ {
			order = append(order, lo-d, hi-1+d)
		}
	}
	for d := 0; d < L; d++ {
		order = append(order, d, L-1-d)
	}
	kept := make([]bool, L)
	count, cost := 0, func(kept []bool, count int) int {
		gaps, prev := 0, true
		for _, k := range kept {
			if !k && prev {
				gaps++
			}
			prev = k
		}
		return count + gaps
	}
	add := func(i int) bool {
		if i < 0 || i >= L || kept[i] {
			return true
		}
		group := []int{i}
		// A box and its tag go together.
		if v[i] == RedactRune && i+1 < L && TagOf(v[i+1]) > 0 && !kept[i+1] {
			group = append(group, i+1)
		}
		if TagOf(v[i]) > 0 && i > 0 && v[i-1] == RedactRune && !kept[i-1] {
			group = append(group, i-1)
		}
		for _, g := range group {
			kept[g] = true
		}
		if cost(kept, count+len(group)) > n {
			for _, g := range group {
				kept[g] = false
			}
			return false
		}
		count += len(group)
		return true
	}
	for k, i := range order {
		if !add(i) {
			if k == 0 {
				// Not one rune of the taint fits: the value's head and tail.
				return shortenValue(v, nil, n)
			}
			// Past here the room is spent. When the taint itself is longer
			// than the room, its start stays: "…q3; curl…" still shows, in
			// red, that the attacker's input is in the value.
			break
		}
	}
	var out []int
	prev := true
	for i, k := range kept {
		if k {
			out = append(out, i)
		} else if prev {
			out = append(out, -1)
		}
		prev = k
	}
	return out
}

// taintMask says which runes of a value of n runes are taint.
func taintMask(tv TraceVar, n int) []bool {
	in := make([]bool, n)
	for _, t := range tv.Taint {
		for k := max(0, t[0]); k < min(n, t[1]); k++ {
			in[k] = true
		}
	}
	return in
}

// plainRunes is the pieces' text joined.
func plainRunes(p []pillPiece) string {
	var b strings.Builder
	for _, x := range p {
		b.WriteString(x.text)
	}
	return b.String()
}

// pillSprites draws a stop's values twice: as the stop's own (changed
// values strong, the taint in the marks' colour, a yellow edge) and as a
// stop passed (all muted). The pill reads as the narrator's note, in the
// narration's sans on the narration's card, not as editor text.
func (s *story) pillSprites(vars []TraceVar, changed []bool, size image.Point, maxW int) (cur, past *image.NRGBA) {
	f := s.fonts.chip
	pieces := s.pillText(vars, maxW)
	bg := mix(s.narrBg(), strongText(s.narrBg()), 0.06)
	strong := strongText(bg)
	muted := mix(strong, bg, 0.42)
	arrow, _, _ := s.traceColours()
	taint := s.ui.HighlightBorder
	if luminance(bg) < 0.35 {
		taint = mix(taint, rgb(0xff, 0xff, 0xff), 0.25)
	}
	draw := func(own bool) *image.NRGBA {
		img := image.NewNRGBA(image.Rectangle{Max: size})
		p := notePainter{img}
		r := img.Rect.Inset(1)
		edgeA := 0.0
		if own {
			edgeA = 0.75
		}
		pill(p, r, float64(r.Dy())/2, bg, arrow, 0.96, edgeA, 1.5)
		x := tracePillPadX
		base := f.baseline(0, size.Y)
		for _, pc := range pieces {
			c := muted
			if own {
				switch pc.role {
				case 1:
					if changed[pc.var_] {
						c = strong
					}
				case 2:
					c = taint
				}
			} else if pc.role == 2 {
				c = mix(taint, bg, 0.3)
			}
			x = f.draw(p, pc.text, utf8.RuneCountInString(pc.text), x, base, c, 1, own && pc.role == 2)
		}
		return img
	}
	return draw(true), draw(false)
}

// notePainter composes onto a transparent image: a sprite drawn later,
// scaled, through an overlay.
type notePainter struct{ img *image.NRGBA }

func (p notePainter) blend(x, y int, c color.NRGBA, a float64) {
	if a <= 0 || !(image.Point{x, y}).In(p.img.Rect) {
		return
	}
	a = clamp01(a) * float64(c.A) / 255
	d := p.img.NRGBAAt(x, y)
	da := float64(d.A) / 255
	oa := a + da*(1-a)
	if oa <= 0 {
		return
	}
	ch := func(s, t uint8) uint8 {
		return uint8(math.Round((float64(s)*a + float64(t)*da*(1-a)) / oa))
	}
	p.img.SetNRGBA(x, y, color.NRGBA{ch(c.R, d.R), ch(c.G, d.G), ch(c.B, d.B), uint8(math.Round(oa * 255))})
}

// blendSprite blends spr into o over r (frame coordinates, any size),
// sampled bilinearly, at alpha.
func blendSprite(o overlay, spr *image.NRGBA, x0, y0, z, alpha float64) {
	if spr == nil || alpha <= 0 {
		return
	}
	sw, sh := spr.Rect.Dx(), spr.Rect.Dy()
	if z == 1 && x0 == math.Trunc(x0) && y0 == math.Trunc(y0) {
		dx, dy := int(x0)+o.dx, int(y0)+o.dy
		xa, xb := max(dx, o.img.Rect.Min.X), min(dx+sw, o.img.Rect.Max.X)
		ya, yb := max(dy, o.img.Rect.Min.Y), min(dy+sh, o.img.Rect.Max.Y)
		for y := ya; y < yb; y++ {
			sy := y - dy
			for x := xa; x < xb; x++ {
				sx := x - dx
				si := spr.PixOffset(spr.Rect.Min.X+sx, spr.Rect.Min.Y+sy)
				a := float64(spr.Pix[si+3]) / 255
				if a <= 1e-4 {
					continue
				}
				c := color.NRGBA{spr.Pix[si], spr.Pix[si+1], spr.Pix[si+2], 0xff}
				blendNRGBAPix(o.img, x, y, c, a*alpha)
				if o.mask != nil {
					o.mask.Pix[o.mask.PixOffset(x, y+o.maskDY)] = 0xff
				}
			}
		}
		return
	}
	swf, shf := float64(sw), float64(sh)
	X0, Y0 := int(math.Floor(x0)), int(math.Floor(y0))
	X1, Y1 := int(math.Ceil(x0+swf*z)), int(math.Ceil(y0+shf*z))
	at := func(x, y int) (float64, float64, float64, float64) {
		if x < 0 || y < 0 || x >= sw || y >= sh {
			return 0, 0, 0, 0
		}
		i := spr.PixOffset(spr.Rect.Min.X+x, spr.Rect.Min.Y+y)
		a := float64(spr.Pix[i+3]) / 255
		return float64(spr.Pix[i]) * a, float64(spr.Pix[i+1]) * a, float64(spr.Pix[i+2]) * a, a
	}
	for y := Y0; y < Y1; y++ {
		for x := X0; x < X1; x++ {
			sx, sy := (float64(x)+0.5-x0)/z-0.5, (float64(y)+0.5-y0)/z-0.5
			ix, iy := int(math.Floor(sx)), int(math.Floor(sy))
			fx, fy := sx-float64(ix), sy-float64(iy)
			var r, g, b, a float64
			for _, q := range [4]struct {
				dx, dy int
				w      float64
			}{{0, 0, (1 - fx) * (1 - fy)}, {1, 0, fx * (1 - fy)}, {0, 1, (1 - fx) * fy}, {1, 1, fx * fy}} {
				if q.w == 0 {
					continue
				}
				cr, cg, cb, ca := at(ix+q.dx, iy+q.dy)
				r, g, b, a = r+cr*q.w, g+cg*q.w, b+cb*q.w, a+ca*q.w
			}
			if a <= 1e-4 {
				continue
			}
			c := color.NRGBA{uint8(math.Round(r / a)), uint8(math.Round(g / a)), uint8(math.Round(b / a)), 0xff}
			o.blend(x, y, c, a*alpha)
		}
	}
}

// ── Timing ───────────────────────────────────────────────────────────────────

// traceLead is how long into stop b its words wait: the pointer's travel
// and its landing, at the story's speed. 0 for a beat that is no stop.
func (s *story) traceLead(st *storyStep, b int) float64 {
	stop := st.stopOf(b)
	if stop == nil {
		return 0
	}
	return (stop.travel + traceLandMS) / s.speed
}

// traceNeed is how long stop b is held: its lead, then its words (or a
// silent stop's least).
func (s *story) traceNeed(st *storyStep, b int) float64 {
	need := traceSilentMS / s.speed
	if strings.TrimSpace(st.Beats[b]) != "" {
		need = math.Max(need, beatMS(st.Beats[b], s.speed))
	}
	return s.traceLead(st, b) + need
}

// traceEnd is when the trace has left: the end of the last stop's span,
// less the settle its stage keeps, so the stage's key frame is clean.
func (s *story) traceEnd(st *storyStep) float64 {
	last := st.stopBeats[len(st.stopBeats)-1]
	_, to := st.beatSpan(last)
	return to - s.settleMS(st, last)
}

// traceSteps is how finely a trace motion is sampled.
func (s *story) traceSteps(ms float64) int {
	if s.fps > 0 {
		return max(1, int(math.Round(ms/s.speed/s.tick)))
	}
	return 4
}

// traceAt fills f's trace fields at t ms into the step.
func (s *story) traceAt(st *storyStep, t float64, f *fxState) {
	f.trBeat, f.trMove, f.trPill, f.trFade = -1, 0, 0, 0
	if len(st.stopBeats) == 0 {
		return
	}
	cur := -1
	for _, b := range st.stopBeats {
		if st.beatAt[b] <= t {
			cur = b
		}
	}
	if cur < 0 || math.IsInf(st.beatAt[cur], 0) {
		return
	}
	end := s.traceEnd(st)
	if t >= end {
		return
	}
	f.trBeat = int8(cur)
	stop := st.stops[cur]
	from := st.beatAt[cur]
	fadeMS := traceFadeMS / s.speed
	n := s.traceSteps(traceFadeMS)
	in := 1.0
	if stop.prev < 0 {
		in = clamp01((t - from) / fadeMS)
	}
	out := clamp01((end - t) / fadeMS)
	f.trFade = int16(math.Round(math.Min(in, out) * float64(n)))
	if travel := stop.travel / s.speed; travel > 0 {
		m := s.traceSteps(stop.travel)
		f.trMove = int16(math.Round(clamp01((t-from)/travel) * float64(m)))
	}
	pin := from + s.traceLead(st, cur)
	p := s.traceSteps(tracePillMS)
	f.trPill = int16(math.Round(clamp01((t-pin)/(tracePillMS/s.speed)) * float64(p)))
}

// traceMove is how far the pointer has got to stop b, eased: 1 for a stop
// it jumped to.
func (s *story) traceMove(st *storyStep, f fxState) float64 {
	stop := st.stops[int(f.trBeat)]
	if stop.travel <= 0 {
		return 1
	}
	return easeInOutCubic(float64(f.trMove) / float64(s.traceSteps(stop.travel)))
}

func easeInOutCubic(t float64) float64 {
	if t < 0.5 {
		return 4 * t * t * t
	}
	u := -2*t + 2
	return 1 - u*u*u/2
}

// traceBand is the band where the pointer is: between the stop before's
// line and this one's as it travels.
func (s *story) traceBand(st *storyStep, f fxState) (y0, y1 float64) {
	stop := st.stops[int(f.trBeat)]
	y0, y1 = float64(stop.band.Min.Y), float64(stop.band.Max.Y)
	if p := st.stopOf(stop.prev); p != nil {
		k := s.traceMove(st, f)
		y0 = float64(p.band.Min.Y) + (y0-float64(p.band.Min.Y))*k
		y1 = float64(p.band.Max.Y) + (y1-float64(p.band.Max.Y))*k
	}
	return y0, y1
}

// ── Drawing ──────────────────────────────────────────────────────────────────

// drawTrace draws the trace's chrome in view v: the band behind the line,
// the dots of the stops passed, their values, the pointer, and this stop's
// values.
func (s *story) drawTrace(o overlay, st *storyStep, f fxState, v zoomView) {
	if f.trBeat < 0 || f.trFade <= 0 {
		return
	}
	a := float64(f.trFade) / float64(s.traceSteps(traceFadeMS))
	stop := st.stops[int(f.trBeat)]
	arrowC, bandC, bandA := s.traceColours()
	off := st.off()
	y0, y1 := s.traceBand(st, f)
	// The band, only where the evidence draws nothing: behind the text.
	br := v.rectF(float64(stop.band.Min.X+off.X), y0+float64(off.Y), float64(stop.band.Max.X+off.X), y1+float64(off.Y))
	br = br.Intersect(o.img.Rect)
	for y := br.Min.Y; y < br.Max.Y; y++ {
		for x := br.Min.X; x < br.Max.X; x++ {
			if st.bare(v, x, y) {
				o.blend(x, y, bandC, bandA*a)
			}
		}
	}
	// The stops passed: a dot each in the pointer's column, and the values
	// of the last few, muted. A line passed again shows its latest.
	shown := map[int]bool{stop.line: true}
	kept := 0
	for i := len(st.stopBeats) - 1; i >= 0; i-- {
		b := st.stopBeats[i]
		if st.beatAt[b] >= st.beatAt[int(f.trBeat)] || b == int(f.trBeat) {
			continue
		}
		p := st.stops[b]
		if st.arrowOn(b) {
			r := st.arrowRect(st.arrowTip, b).Add(off)
			cx := float64(r.Max.X) - traceDotR - 2
			cy := float64(r.Min.Y+r.Max.Y) / 2
			x, y := v.point(cx, cy)
			diskOverlay(o, x, y, traceDotR, arrowC, 0.55*a)
		}
		if shown[p.line] || p.past == nil || kept >= traceKeepPills {
			continue
		}
		shown[p.line] = true
		kept++
		x, y := v.point(float64(p.pill.Min.X+off.X), float64(p.pill.Min.Y+off.Y))
		blendSprite(o, p.past, x, y, v.z, tracePastA*a)
	}
	// The pointer; where there is no room beside the pane, a bar at the
	// start of the band.
	if st.arrowOn(int(f.trBeat)) {
		r := st.Geo.Rows[stop.rows[0]].Rect
		cy := y0 + float64(r.Dy())/2
		tipX, tipY := v.point(float64(st.arrowTip+off.X), cy+float64(off.Y))
		drawArrowHead(o, tipX, tipY, arrowC, s.ui.Bg, a)
	} else {
		bar := v.rectF(float64(stop.band.Min.X+off.X), y0+float64(off.Y), float64(stop.band.Min.X+off.X+traceBarW), y1+float64(off.Y)).Intersect(o.img.Rect)
		o.fill(bar, arrowC, 0.95*a)
	}
	s.drawWatch(o, st, f, a)
	// This stop's values, once the pointer has landed.
	if stop.cur != nil && f.trPill > 0 {
		k := float64(f.trPill) / float64(s.traceSteps(tracePillMS))
		x, y := v.point(float64(stop.pill.Min.X+off.X)-6*(1-easeOut(k)), float64(stop.pill.Min.Y+off.Y))
		blendSprite(o, stop.cur, x, y, v.z, easeOut(k)*a)
	}
}

// bare reports whether the frame pixel (x, y) shows evidence background
// only: every step pixel it is sampled from is the same in Final and Blank.
func (st *storyStep) bare(v zoomView, x, y int) bool {
	w := st.Final.Rect.Dx()
	at := func(px, py int) bool {
		p := image.Pt(px, py)
		if !p.In(st.Final.Rect) {
			return false
		}
		if len(st.barePx) == 0 {
			i := st.Final.PixOffset(p.X, p.Y)
			j := st.Blank.PixOffset(p.X, p.Y)
			return st.Final.Pix[i] == st.Blank.Pix[j] && st.Final.Pix[i+1] == st.Blank.Pix[j+1] && st.Final.Pix[i+2] == st.Blank.Pix[j+2]
		}
		return st.barePx[(py-st.Final.Rect.Min.Y)*w+px-st.Final.Rect.Min.X]
	}
	if v.z == 1 && v.x == math.Trunc(v.x) && v.y == math.Trunc(v.y) {
		return at(x+int(v.x)-st.ox, y+int(v.y)-st.oy)
	}
	sx := (float64(x)+0.5)/v.z + v.x - float64(st.ox) - 0.5
	sy := (float64(y)+0.5)/v.z + v.y - float64(st.oy) - 0.5
	x0, y0 := int(math.Floor(sx)), int(math.Floor(sy))
	for dy := 0; dy <= 1; dy++ {
		for dx := 0; dx <= 1; dx++ {
			if !at(x0+dx, y0+dy) {
				return false
			}
		}
	}
	return true
}

// drawArrowHead is a debugger's "paused here" pointer: a filled arrow, its
// tip at (tx, ty) pointing right, a hairline of edge so it reads on any
// surface.
func drawArrowHead(o overlay, tx, ty float64, c, edge color.NRGBA, alpha float64) {
	w, h := float64(traceArrowW), float64(traceArrowH)
	body := w * 0.45
	x0 := tx - w
	sdf := func(px, py float64) float64 {
		// A box from x0 to tx-body+1, the half height of the shaft, and
		// a triangle from there to the tip.
		dy := math.Abs(py - ty)
		shaft := math.Max(math.Max(x0-px, px-(tx-w*0.45+1)), dy-h*0.3)
		tri := triDist(px, py, [2]float64{tx, ty}, [2]float64{tx - body, ty - h/2}, [2]float64{tx - body, ty + h/2})
		return math.Min(shaft, tri)
	}
	for y := int(ty - h/2 - 2); y <= int(ty+h/2+2); y++ {
		for x := int(x0 - 2); x <= int(tx+2); x++ {
			d := sdf(float64(x)+0.5, float64(y)+0.5)
			if cov := clamp01(0.5 - d); cov > 0 {
				o.blend(x, y, c, cov*alpha)
			}
			if cov := clamp01(1 - math.Abs(d+0.5)); cov > 0 && luminance(edge) > 0.4 {
				o.blend(x, y, mix(c, rgb(0, 0, 0), 0.35), cov*alpha*0.8)
			}
		}
	}
}

// point maps an area point into the frame.
func (v zoomView) point(x, y float64) (float64, float64) {
	return (x - v.x) * v.z, (y - v.y) * v.z
}

// rectF maps an area rectangle given in floats into the frame.
func (v zoomView) rectF(x0, y0, x1, y1 float64) image.Rectangle {
	ax, ay := v.point(x0, y0)
	bx, by := v.point(x1, y1)
	return image.Rect(int(math.Round(ax)), int(math.Round(ay)), int(math.Round(bx)), int(math.Round(by)))
}

// traceRun is the run of stops around stop b that each has (one after
// another, nothing between, in one stage): from its first's start to its
// last's end, less the settle its stage keeps.
func (s *story) traceRun(st *storyStep, b int, has func(BeatFX) bool) (from, end float64) {
	i := slicesIndexInt(st.stopBeats, b)
	lo, hi := i, i
	next := func(a, c int) bool {
		return c == a+1 && has(st.fx(c)) && st.beatStage[c] == st.beatStage[a]
	}
	for lo > 0 && next(st.stopBeats[lo-1], st.stopBeats[lo]) && has(st.fx(st.stopBeats[lo-1])) {
		lo--
	}
	for hi+1 < len(st.stopBeats) && next(st.stopBeats[hi], st.stopBeats[hi+1]) {
		hi++
	}
	last := st.stopBeats[hi]
	_, to := st.beatSpan(last)
	return st.beatAt[st.stopBeats[lo]], to - s.settleMS(st, last)
}

func slicesIndexInt(v []int, x int) int {
	for i, y := range v {
		if y == x {
			return i
		}
	}
	return -1
}

// planTraceCamera sets the camera's window at each stop of a zooming run:
// the window before while the line stays well inside it, else the stop's
// own peak.
func (s *story) planTraceCamera(st *storyStep) {
	prev := -1
	for _, b := range st.stopBeats {
		if !st.fx(b).Zoom {
			prev = -1
			continue
		}
		x, y, w, h := s.peak(st, b)
		if pw, ok := st.trWin[prev]; ok && prev == b-1 {
			keep := st.lines(b).Add(st.off())
			in := float64(zoomPad) / 2
			if float64(keep.Min.X) >= pw[0]+in && float64(keep.Max.X) <= pw[0]+pw[2]-in &&
				float64(keep.Min.Y) >= pw[1]+in && float64(keep.Max.Y) <= pw[1]+pw[3]-in {
				x, y, w, h = pw[0], pw[1], pw[2], pw[3]
			}
		}
		if st.trWin == nil {
			st.trWin = map[int][4]float64{}
		}
		st.trWin[b] = [4]float64{x, y, w, h}
		prev = b
	}
}

// window is the camera's window at its peak for f: the beat's own peak,
// or on a trace, the stop's window, panned from the stop before's as the
// pointer travels.
func (s *story) window(st *storyStep, f fxState) (x, y, w float64) {
	b := int(f.beat)
	cw, ok := st.trWin[b]
	if !ok {
		x, y, w, _ = s.peak(st, b)
		return x, y, w
	}
	x, y, w = cw[0], cw[1], cw[2]
	stop := st.stops[b]
	if pw, ok := st.trWin[stop.prev]; ok && stop.prev == b-1 && int(f.trBeat) == b {
		k := s.traceMove(st, f)
		x = pw[0] + (x-pw[0])*k
		y = pw[1] + (y-pw[1])*k
		w = pw[2] * math.Pow(w/pw[2], k)
	}
	return x, y, w
}
