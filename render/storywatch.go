package render

import (
	"image"
	"image/color"
	"strconv"
	"unicode/utf8"
)

// The watch panel is a debugger's "Variables" pane beside a traced code
// step: every value the trace has shown so far, whole (wrapped, not cut to
// the room a line leaves), the ones the current stop changed lit and
// barred in the pointer's yellow, the taint in the marks' red. It is
// chrome, drawn through the overlay like the pointer: the narrator's
// words, scrubbed like them, on the narrator's surface, never on evidence.

const (
	watchW        = 560 // the panel's width
	watchGap      = 26  // between the window and the panel
	watchPad      = 18
	watchRowGap   = 12
	watchMaxLines = 4  // a value longer than this many lines is shortened
	watchEdge     = 18 // the panel's margin from the area's edge when zoomed
	watchTitle    = "Variables"
	watchShadow   = 16 // the sprite's margin, which holds the panel's shadow
)

// watches reports whether the step shows its trace values in the panel:
// a stop has values, and the step did not ask for them inline.
func watches(st *StoryStep) bool {
	if st.WatchInline || st.Geo == nil {
		return false
	}
	for b, fx := range st.BeatFX {
		if fx.Line > 0 && b < len(st.BeatVars) && len(st.BeatVars[b]) > 0 {
			return true
		}
	}
	return false
}

// watchAt is where the panel starts, in step coordinates: right of the
// window, or of the render when it has no window.
func watchAt(st *StoryStep) image.Point {
	x, y := st.Final.Rect.Dx(), 0
	if w := st.Geo.Window; !w.Empty() {
		x, y = w.Max.X, w.Min.Y
	} else if len(st.Geo.Panels) > 0 {
		y = st.Geo.Panels[0].Rect.Min.Y
	}
	return image.Pt(x+watchGap, y)
}

// watchExt is how far right of its render a step needs room for the panel.
func watchExt(st *StoryStep) int {
	if !watches(st) {
		return 0
	}
	return max(0, watchAt(st).X+watchW+watchEdge-st.Final.Rect.Dx())
}

// watchVar is one row of the panel.
type watchVar struct {
	v       TraceVar
	changed bool
}

// layoutWatch draws the panel for every stop: the values seen so far, in
// the order they first came, the stop's own marked as changed.
func (s *story) layoutWatch(st *storyStep) {
	var scope []watchVar
	maxH := s.lay.ContentH - 2*watchEdge
	for _, b := range st.stopBeats {
		for i := range scope {
			scope[i].changed = false
		}
		for _, v := range st.vars(b) {
			found := false
			for i := range scope {
				if scope[i].v.Name == v.Name {
					scope[i].changed = scope[i].v.Value != v.Value
					scope[i].v = v
					found = true
				}
			}
			if !found {
				scope = append(scope, watchVar{v: v, changed: true})
			}
		}
		if len(scope) == 0 {
			continue
		}
		stop := st.stops[b]
		rows := scope
		hidden := 0
		for {
			title := st.WatchTitle
			if title == "" {
				title = watchTitle
			}
			at := "L" + strconv.Itoa(stop.line)
			if len(st.Geo.Panels) > 1 && stop.panel < len(st.Geo.Panels) {
				// Two panes number their lines apart: the head says which.
				at = st.Geo.Panels[stop.panel].Title + " " + at
			}
			stop.watch = s.watchSprite(rows, title, at, hidden)
			if stop.watch.Rect.Dy()-2*watchShadow <= maxH || len(rows) <= 1 {
				break
			}
			// Too tall: the oldest value the stop did not change goes; when
			// the stop changed them all, the last. The panel says how many
			// it leaves out.
			drop := len(rows) - 1
			hidden++
			for i, r := range rows {
				if !r.changed {
					drop = i
					break
				}
			}
			rows = append(append([]watchVar{}, rows[:drop]...), rows[drop+1:]...)
		}
	}
	at := watchAt(&st.StoryStep)
	st.watchAt, st.hasWatch = at, true
}

// watchLine is one wrapped line of a value: runs of plain and taint text.
type watchLine []pillPiece

// wrapValue breaks a value into lines at most w wide, shortened around its
// taint when it would take more than watchMaxLines.
func (s *story) wrapValue(v TraceVar, w int) []watchLine {
	f := s.fonts.callout
	rs := []rune(v.Value)
	taint := taintMask(v, len(rs))
	type cell struct {
		r    rune
		role int8
		w    int
	}
	wrap := func(keep []int) []watchLine {
		cells := make([]cell, 0, len(keep))
		for _, k := range keep {
			c := cell{r: ellipsis, role: 1}
			if k >= 0 {
				c.r = rs[k]
				if taint[k] {
					c.role = 2
				}
			}
			c.w = f.runeW(c.r, c.role == 2)
			cells = append(cells, c)
		}
		var lines []watchLine
		emit := func(line []cell) {
			var out watchLine
			for a := 0; a < len(line); {
				b := a
				for b < len(line) && line[b].role == line[a].role {
					b++
				}
				run := make([]rune, 0, b-a)
				for _, c := range line[a:b] {
					run = append(run, c.r)
				}
				out = append(out, pillPiece{text: string(run), role: line[a].role})
				a = b
			}
			lines = append(lines, out)
		}
		for start := 0; start < len(cells); {
			x, end := 0, start
			for end < len(cells) && (x+cells[end].w <= w || end == start) {
				x += cells[end].w
				end++
			}
			if end < len(cells) {
				// Break after the last space of the line's second half,
				// so a word stays whole when it can.
				for k := end - 1; k > start+(end-start)/2; k-- {
					if cells[k].r == ' ' {
						end = k + 1
						break
					}
				}
			}
			emit(cells[start:end])
			start = end
		}
		return lines
	}
	n := len(rs)
	lines := wrap(shortenValue(rs, v.Taint, n))
	for len(lines) > watchMaxLines && n > 8 {
		n -= max(1, n/16)
		lines = wrap(shortenValue(rs, v.Taint, n))
	}
	if len(lines) == 0 {
		lines = []watchLine{{{text: "", role: 1}}}
	}
	return lines
}

// watchSprite draws the panel for rows, at the stop on line.
func (s *story) watchSprite(rows []watchVar, title, at string, hidden int) *image.NRGBA {
	f := s.fonts.callout
	lh := f.ascent + f.descent + 7
	textW := watchW - 2*watchPad - 10
	wrapped := make([][]watchLine, len(rows))
	h := watchPad + lh + 12
	for i, r := range rows {
		wrapped[i] = s.wrapValue(r.v, textW)
		h += lh + len(wrapped[i])*lh + watchRowGap
	}
	h += watchPad - watchRowGap
	if hidden > 0 {
		h += lh
	}
	// The panel floats over the code when the camera zooms: a shadow
	// under it and a solid surface keep it apart from the text behind.
	full := image.NewNRGBA(image.Rect(0, 0, watchW+2*watchShadow, h+2*watchShadow))
	sp := notePainter{full}
	for y := 0; y < full.Rect.Dy(); y++ {
		for x := 0; x < full.Rect.Dx(); x++ {
			d := roundRectDist(float64(x)+0.5, float64(y)+0.5-4, watchShadow, watchShadow, watchShadow+watchW, float64(watchShadow+h), 12)
			if k := 1 - d/watchShadow; d > -2 && k > 0 {
				sp.blend(x, y, color.NRGBA{0, 0, 0, 0xff}, 0.42*k*k)
			}
		}
	}
	p := offsetPainter{sp, watchShadow, watchShadow}
	box := image.Rect(0, 0, watchW, h)
	bg := mix(s.narrBg(), strongText(s.narrBg()), 0.05)
	strong := strongText(bg)
	muted := mix(strong, bg, 0.45)
	arrow, _, _ := s.traceColours()
	taint := s.ui.HighlightBorder
	if luminance(bg) < 0.35 {
		taint = mix(taint, rgb(0xff, 0xff, 0xff), 0.25)
	}
	pill(p, box.Inset(1), 12, bg, mix(bg, strong, 0.22), 1, 1, 1.2)
	// The head: what the panel is, and the line the values are read at.
	y := watchPad
	f.draw(p, title, -1, watchPad, f.baseline(y, lh), muted, 1, true)
	f.draw(p, at, -1, watchW-watchPad-f.width(at, true), f.baseline(y, lh), mix(arrow, bg, 0.15), 1, true)
	y += lh + 5
	for x := watchPad; x < watchW-watchPad; x++ {
		p.blend(x, y, strong, 0.12)
	}
	y += 7
	for i, r := range rows {
		top := y
		name := strong
		val := muted
		if r.changed {
			val = strong
		} else {
			name = mix(strong, bg, 0.3)
		}
		f.draw(p, r.v.Name, -1, watchPad+10, f.baseline(y, lh), mix(name, s.ui.TabAccent, 0.35), 1, true)
		y += lh
		for _, ln := range wrapped[i] {
			x := watchPad + 10
			for _, pc := range ln {
				c := val
				if pc.role == 2 {
					c = taint
					if !r.changed {
						c = mix(taint, bg, 0.25)
					}
				}
				x = f.draw(p, pc.text, utf8.RuneCountInString(pc.text), x, f.baseline(y, lh), c, 1, pc.role == 2 && r.changed)
			}
			y += lh
		}
		if r.changed {
			// The stop's own values: a bar in the pointer's yellow.
			for yy := top + 3; yy < y-3; yy++ {
				for xx := watchPad; xx < watchPad+3; xx++ {
					p.blend(xx, yy, arrow, 0.95)
				}
			}
		}
		y += watchRowGap
	}
	if hidden > 0 {
		// Values left out for room: said, not silently dropped.
		f.draw(p, "… +"+strconv.Itoa(hidden), -1, watchPad+10, f.baseline(y-watchRowGap+4, lh), muted, 1, false)
	}
	return full
}

// offsetPainter paints through p, moved by (dx, dy).
type offsetPainter struct {
	p      painter
	dx, dy int
}

func (o offsetPainter) blend(x, y int, c color.NRGBA, a float64) { o.p.blend(x+o.dx, y+o.dy, c, a) }

// watchRect is where the panel is drawn in the frame for f: beside the
// window, and at the area's right edge as the camera zooms in (the code
// under it is scaled; the panel is not).
func (s *story) watchRect(st *storyStep, f fxState, spr *image.NRGBA) image.Rectangle {
	k := 0.0
	if f.zoomK > 0 {
		k = easeInOut(float64(f.zoomK) / float64(s.zoomSteps()))
	}
	x0, y0 := s.baseView(st).point(float64(st.ox+st.watchAt.X), float64(st.oy+st.watchAt.Y))
	x1, y1 := float64(s.lay.Width-watchW-watchEdge), float64(watchEdge)
	x, y := x0+(x1-x0)*k, y0+(y1-y0)*k
	y = min(y, float64(s.lay.ContentH-(spr.Rect.Dy()-2*watchShadow)-watchEdge))
	y = max(y, float64(watchEdge))
	return image.Rect(int(x), int(y), int(x)+spr.Rect.Dx()-2*watchShadow, int(y)+spr.Rect.Dy()-2*watchShadow)
}

// drawWatch draws the panel for the stop f is at: the stop before's while
// the pointer travels, then this stop's, faded across.
func (s *story) drawWatch(o overlay, st *storyStep, f fxState, a float64) {
	if !st.hasWatch {
		return
	}
	stop := st.stops[int(f.trBeat)]
	k := easeOut(float64(f.trPill) / float64(s.traceSteps(tracePillMS)))
	var prev *image.NRGBA
	if p := st.stops[stop.prev]; p != nil {
		prev = p.watch
	}
	cur := stop.watch
	if cur == nil {
		cur, k = prev, 1
	}
	if prev != nil && prev != cur && k < 1 {
		r := s.watchRect(st, f, prev)
		// The panel before stays whole under the new one as it comes in:
		// two half-faded panels would let the code show through both.
		blendSprite(o, prev, float64(r.Min.X-watchShadow), float64(r.Min.Y-watchShadow), 1, a)
	}
	if cur != nil {
		r := s.watchRect(st, f, cur)
		ka := k
		if prev == nil || prev == cur {
			ka = max(k, b2f(prev == cur))
		}
		blendSprite(o, cur, float64(r.Min.X-watchShadow), float64(r.Min.Y-watchShadow), 1, a*ka)
	}
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
