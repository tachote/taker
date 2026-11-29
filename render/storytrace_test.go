package render

import (
	"image"
	"io"
	"strings"
	"testing"

	"github.com/tachote/taker/highlight"
)

const traceSrc = `export async function handler(req, res) {
  const customerId = req.params.id;
  const cards = await getCards(customerId);
  res.json(cards);
}

async function getCards(customerId) {
  const db = await connect();
  const queryString = "SELECT * FROM cards WHERE customer = '" + customerId + "'";
  const rows = await db.query(queryString);
  return rows;
}
`

// traceStep is a snap step of traceSrc; marked, it marks the concatenated
// input on line 9.
func traceStep(t *testing.T, marked bool) StoryStep {
	t.Helper()
	lines, err := highlight.Tokenize(traceSrc, "javascript", "cards.mjs", DefaultTheme.Chroma)
	if err != nil {
		t.Fatal(err)
	}
	var out [3]*image.NRGBA
	geo := &Geometry{}
	for v := VariantFinal; v <= VariantBlank; v++ {
		cfg := &Config{Lines: lines, Title: "cards.mjs", Theme: DefaultTheme, noWarn: true,
			WindowChrome: true, Shadow: true, Variant: v}
		if marked {
			at := strings.Index(strings.Split(traceSrc, "\n")[8], "customerId + ")
			cfg.HighlightLines = highlight.Marks{9: {{Start: at, End: at + len("customerId")}}}
		}
		if v == VariantFinal {
			cfg.Geometry = geo
		}
		img, err := Render(cfg)
		if err != nil {
			t.Fatal(err)
		}
		out[v] = img
	}
	return StoryStep{Label: "Code", Final: out[0], NoMarks: out[1], Blank: out[2], Geo: geo, Animate: AnimReveal}
}

// traced sets a walk through traceSrc on st: an intro, then stops with
// values, a silent one, and fx on every stop.
func traced(st *StoryStep, fx BeatFX) {
	st.Beats = []string{"handler() passes the id to the query.", "The id comes from the URL.", "", "It is pasted into the SQL.", "And run as is."}
	lines := []int{0, 2, 3, 9, 10}
	st.BeatFX = make([]BeatFX, len(lines))
	for i, n := range lines {
		if n > 0 {
			st.BeatFX[i] = fx
			st.BeatFX[i].Line = n
		}
	}
	taint := func(v string) [][2]int {
		i := strings.Index(v, "x'OR")
		return [][2]int{{len([]rune(v[:i])), len([]rune(v[:i])) + 4}}
	}
	st.BeatVars = [][]TraceVar{nil,
		{{Name: "customerId", Value: "x'OR", Taint: taint("x'OR")}}, nil,
		{{Name: "customerId", Value: "x'OR", Taint: taint("x'OR")}, {Name: "queryString", Value: "SELECT * FROM cards WHERE customer = 'x'OR'", Taint: taint("customer = 'x'OR'")}},
		{{Name: "rows", Value: "3 rows"}}}
}

// Every pixel of a trace's frames is a render's or an overlay's, at a
// zoom and a focus too; and with nothing else lit, what the trace draws
// inside the evidence lies only where Final and Blank are the same: the
// band is behind the text, the pointer and the values on free surface.
func TestTraceFramesComeFromRenders(t *testing.T) {
	for _, tc := range []struct {
		name   string
		marked bool
		fx     BeatFX
		strict bool
	}{
		{"plain", false, BeatFX{}, true},
		{"focus+zoom", true, BeatFX{Focus: true, Zoom: true}, false},
		{"zoom", false, BeatFX{Zoom: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := traceStep(t, tc.marked)
			traced(&st, tc.fx)
			steps := []StoryStep{st}
			lay, err := LayoutStory(steps)
			if err != nil {
				t.Fatal(err)
			}
			if lay.Width <= st.Final.Rect.Dx() {
				t.Fatalf("%s: the step is not widened for the pointer: %d", tc.name, lay.Width)
			}
			changed, frames := 0, 0
			cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 4, HoldMS: 300, LastHoldMS: 300}
			placed, err := newStory(cfg)
			if err != nil {
				t.Fatal(err)
			}
			ox, oy := placed.steps[0].ox, placed.steps[0].oy
			cfg.observe = func(fr *image.NRGBA, mask *image.Alpha, info frameInfo) {
				if info.step < 0 || info.transition {
					return
				}
				frames++
				for y := flowBandH; y < flowBandH+lay.ContentH; y++ {
					for x := 0; x < fr.Rect.Dx(); x++ {
						got := fr.NRGBAAt(x, y)
						p := image.Pt(x-ox, y-flowBandH-oy)
						in := p.In(st.Final.Rect)
						var f, n, b = DefaultTheme.UI.ChromeBg, DefaultTheme.UI.ChromeBg, DefaultTheme.UI.ChromeBg
						if in {
							f, n, b = st.Final.NRGBAAt(p.X, p.Y), st.NoMarks.NRGBAAt(p.X, p.Y), st.Blank.NRGBAAt(p.X, p.Y)
						}
						if got == f || got == n || got == b {
							continue
						}
						if mask.AlphaAt(x, y).A == 0 {
							t.Fatalf("%s: pixel (%d,%d) = %v is in no render and no overlay", tc.name, x, y, got)
						}
						changed++
						if tc.strict && in && f != b {
							t.Fatalf("%s: the trace drew over evidence ink at step pixel %v: %v (final %v, blank %v)", tc.name, p, got, f, b)
						}
					}
				}
			}
			for _, video := range []bool{false, true} {
				frames, changed = 0, 0
				if video {
					_, err = RenderStoryVideo(cfg, func(int, int, float64) (io.Writer, error) { return nil, nil })
				} else {
					_, err = RenderStory(cfg)
				}
				if err != nil {
					t.Fatal(err)
				}
				if frames < 10 || changed == 0 {
					t.Fatalf("%s video %v: %d frames, %d pixels drawn", tc.name, video, frames, changed)
				}
			}
		})
	}
}

// The pointer and the values never cover a glyph, a mark or a box, and the
// values of two stops never meet.
func TestTraceKeepsOffInk(t *testing.T) {
	st := traceStep(t, true)
	traced(&st, BeatFX{})
	st.WatchInline = true
	s, err := newStory(&StoryConfig{Steps: []StoryStep{st}, Theme: DefaultTheme, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	ss := s.steps[0]
	if !ss.hasArrow || len(ss.stopBeats) != 4 {
		t.Fatalf("arrow %v, stops %v", ss.hasArrow, ss.stopBeats)
	}
	pills := 0
	var seen []image.Rectangle
	for _, b := range ss.stopBeats {
		stop := ss.stops[b]
		boxes := []image.Rectangle{ss.arrowRect(ss.arrowTip, b)}
		if !stop.pill.Empty() {
			pills++
			boxes = append(boxes, stop.pill)
			for _, o := range seen {
				if o.Overlaps(stop.pill) {
					t.Errorf("beat %d: values %v meet %v", b, stop.pill, o)
				}
			}
			seen = append(seen, stop.pill)
		}
		for _, r := range boxes {
			for _, g := range taken(ss.Geo) {
				if g.Overlaps(r) {
					t.Fatalf("beat %d: %v covers %v", b, r, g)
				}
			}
		}
		if got := ss.region(b); got != stop.ink {
			t.Errorf("beat %d points at %v, not its line %v", b, got, stop.ink)
		}
	}
	if pills != 3 {
		t.Errorf("%d stops show values, want 3", pills)
	}
}

// Stops play after the reveal and in order; the words wait for the
// pointer; the trace has left when the stage settles, so its key frame is
// clean; a silent stop is held.
func TestTraceTiming(t *testing.T) {
	st := traceStep(t, false)
	traced(&st, BeatFX{})
	s, err := newStory(&StoryConfig{Steps: []StoryStep{st}, Theme: DefaultTheme, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	ss := s.steps[0]
	for i := 1; i < len(ss.stopBeats); i++ {
		a, b := ss.stopBeats[i-1], ss.stopBeats[i]
		if ss.beatAt[b] <= ss.beatAt[a] {
			t.Fatalf("stop %d starts at %v, before stop %d at %v", b, ss.beatAt[b], a, ss.beatAt[a])
		}
		if ss.lead[b] < ss.stops[b].travel {
			t.Errorf("stop %d: words lead %v, under the travel %v", b, ss.lead[b], ss.stops[b].travel)
		}
	}
	silent := ss.stopBeats[1]
	if from, to := ss.beatSpan(silent); to-from < traceSilentMS {
		t.Errorf("the silent stop is held %v ms", to-from)
	}
	end := s.traceEnd(ss)
	if f := s.fxAt(ss, -1, end); f.trBeat >= 0 || f.trFade > 0 {
		t.Errorf("the trace still shows at its end: %+v", f)
	}
	mid := ss.beatAt[ss.stopBeats[2]] + ss.lead[ss.stopBeats[2]] + 300
	if f := s.fxAt(ss, ss.stopBeats[2], mid); int(f.trBeat) != ss.stopBeats[2] || f.trFade <= 0 || f.trPill <= 0 {
		t.Errorf("mid-stop: %+v", f)
	}
}

// Across a run of zooming stops the camera never pulls back between them:
// it goes in once, pans, and comes out once.
func TestTraceZoomHoldsAcrossStops(t *testing.T) {
	st := traceStep(t, false)
	traced(&st, BeatFX{Zoom: true})
	s, err := newStory(&StoryConfig{Steps: []StoryStep{st}, Theme: DefaultTheme, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	ss := s.steps[0]
	first, last := ss.stopBeats[0], ss.stopBeats[len(ss.stopBeats)-1]
	from := ss.beatAt[first] + zoomMS + 20
	_, to := ss.beatSpan(last)
	to -= s.settleMS(ss, last) + zoomMS + 20
	full := s.zoomSteps()
	for tm := from; tm < to; tm += 10 {
		b := s.narrAt(ss, tm).beat
		if f := s.fxAt(ss, b, tm); int(f.zoomK) != full {
			t.Fatalf("at %.0f ms (beat %d) the zoom is %d of %d", tm, b, f.zoomK, full)
		}
	}
	if len(ss.trWin) != len(ss.stopBeats) {
		t.Errorf("windows %v for stops %v", ss.trWin, ss.stopBeats)
	}
}

func TestTraceLines(t *testing.T) {
	g := &Geometry{Rows: []RowGeom{{Line: 3}, {Line: 4}, {Line: 4, Continuation: true}, {Line: 5}, {Gap: true}, {Line: 9}, {Line: 11}, {Line: 12}}}
	if got := g.TraceLines(); got != "3-5, 9, 11-12" {
		t.Errorf("TraceLines = %q", got)
	}
	for n, want := range map[int]bool{3: true, 4: true, 6: false, 9: true, 10: false, 12: true} {
		if g.ShowsLine(n) != want {
			t.Errorf("ShowsLine(%d) = %v", n, !want)
		}
	}
}

// A shortened value keeps its taint in view, with its head and tail, and
// never parts a box from its tag.
func TestShortenValueKeepsTaint(t *testing.T) {
	show := func(v string, taint [][2]int, n int) string {
		rs := []rune(v)
		var b strings.Builder
		for _, k := range shortenValue(rs, taint, n) {
			if k < 0 {
				b.WriteRune(ellipsis)
			} else {
				b.WriteRune(rs[k])
			}
		}
		return b.String()
	}
	q := "SELECT bin, last4 FROM cards WHERE customer_id = 'x'OR'1'='1' AND bin IS NOT NULL"
	at := len([]rune(q[:strings.Index(q, "x'OR")]))
	taint := [][2]int{{at, at + len("x'OR'1'='1")}}
	for _, n := range []int{60, 40, 24, 16} {
		got := show(q, taint, n)
		if len([]rune(got)) > n || !strings.Contains(got, "x'OR'1'='1") {
			t.Errorf("n=%d: %q", n, got)
		}
	}
	if got := show(q, taint, 40); !strings.HasPrefix(got, "SELECT") || !strings.HasSuffix(got, "NULL") {
		t.Errorf("no head or tail: %q", got)
	}
	if got := show(q, taint, 8); len([]rune(got)) > 8 || !strings.Contains(got, "…") || !strings.Contains(got, "x'OR") {
		t.Errorf("taint wider than the room: %q", got)
	}
	if got := show("abcdefghij", nil, 7); got != "abc…hij" {
		t.Errorf("no taint: %q", got)
	}
	boxed := "key " + string(RedactRune) + string(TagRune(1)) + " and more text here"
	for n := 3; n < len([]rune(boxed)); n++ {
		rs := []rune(show(boxed, nil, n))
		for i, r := range rs {
			if r == RedactRune && (i+1 >= len(rs) || TagOf(rs[i+1]) == 0) || TagOf(r) > 0 && (i == 0 || rs[i-1] != RedactRune) {
				t.Fatalf("n=%d: a box and its tag parted: %q", n, string(rs))
			}
		}
	}
}

// The watch panel sits beside the window, never on it; it holds every
// value the trace has shown so far, the stop's own marked; a stop with no
// values keeps the panel of the stop before.
func TestWatchPanel(t *testing.T) {
	st := traceStep(t, true)
	traced(&st, BeatFX{})
	lay, err := LayoutStory([]StoryStep{st})
	if err != nil {
		t.Fatal(err)
	}
	s, err := newStory(&StoryConfig{Steps: []StoryStep{st}, Theme: DefaultTheme, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	ss := s.steps[0]
	if !ss.hasWatch {
		t.Fatal("no watch panel")
	}
	var heights []int
	for _, b := range ss.stopBeats {
		stop := ss.stops[b]
		if stop.cur != nil {
			t.Errorf("beat %d: a pill beside the panel", b)
		}
		if len(ss.vars(b)) == 0 {
			continue
		}
		if stop.watch == nil {
			t.Fatalf("beat %d: values and no panel", b)
		}
		heights = append(heights, stop.watch.Rect.Dy())
		r := s.watchRect(ss, fxState{}, stop.watch)
		win := ss.Geo.Window.Add(ss.off())
		if win.Empty() {
			win = ss.Final.Rect.Add(ss.off())
		}
		if r.Overlaps(win) {
			t.Errorf("beat %d: the panel %v is on the window %v", b, r, win)
		}
		if r.Min.X < 0 || r.Max.X > lay.Width || r.Min.Y < 0 || r.Max.Y > lay.ContentH {
			t.Errorf("beat %d: the panel %v leaves the %dx%d area", b, r, lay.Width, lay.ContentH)
		}
	}
	// One value, then two, then three: the panel grows with the scope.
	if len(heights) != 3 || heights[0] >= heights[1] || heights[1] >= heights[2] {
		t.Errorf("panel heights %v, want them to grow as values come in", heights)
	}
	long := TraceVar{Name: "q", Value: strings.Repeat("SELECT a, b FROM t WHERE c = 1 AND ", 30)}
	if n := len(s.wrapValue(long, watchW-2*watchPad-10)); n > watchMaxLines {
		t.Errorf("a long value takes %d lines, past %d", n, watchMaxLines)
	}
}
