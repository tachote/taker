package render

import (
	"bytes"
	"crypto/sha256"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"

	"golang.org/x/image/draw"
	"golang.org/x/image/math/f64"
)

// taken is every rectangle of a step a bubble must keep off, in step
// coordinates: non-space glyph cells, redaction boxes and marks.
func taken(geo *Geometry) []image.Rectangle {
	var out []image.Rectangle
	for _, r := range geo.Rows {
		for i, ink := range r.Ink {
			if ink {
				out = append(out, r.Cell(i))
			}
		}
	}
	out = append(out, geo.Redactions...)
	for _, m := range geo.Marks {
		out = append(out, m.Rect)
	}
	return out
}

// A callout bubble and its pointer never cover a glyph, a box or a mark:
// callout rect ∩ non-space glyph rects = ∅, at the zoom's peak too.
func TestCalloutKeepsOffGlyphs(t *testing.T) {
	for _, zoom := range []bool{false, true} {
		steps := storySteps(t)
		steps[1].Beats = []string{"The query is built by concatenating user input, so a quote in the name ends the string."}
		steps[1].BeatFX = []BeatFX{{Pin: 1, Callout: true, Zoom: zoom}}
		steps[2].BeatFX = []BeatFX{{Callout: true, Zoom: zoom}}
		EvenHeights(steps) // flows even their steps before playing them
		s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1})
		if err != nil {
			t.Fatal(err)
		}
		placed := 0
		for _, st := range s.steps {
			for b, pl := range st.callouts {
				placed++
				v := s.peakView(st, b)
				zoomed := v.z > s.baseView(st).z+1e-9
				if zoom != zoomed {
					t.Fatalf("zoom %v: view %+v, base %+v", zoom, v, s.baseView(st))
				}
				for _, g := range taken(st.Geo) {
					c := v.rect(g.Add(image.Pt(st.ox, 0)))
					if c.Overlaps(pl.rect) {
						t.Fatalf("step %d beat %d zoom %v: bubble %v covers %v", st.idx, b, zoom, pl.rect, c)
					}
					for y := c.Min.Y; y < c.Max.Y; y++ {
						for x := c.Min.X; x < c.Max.X; x++ {
							if triDist(float64(x)+0.5, float64(y)+0.5, pl.tip, pl.b0, pl.b1) <= 0.5 {
								t.Fatalf("step %d beat %d: pointer covers %v at %d,%d", st.idx, b, c, x, y)
							}
						}
					}
				}
				if !pl.rect.In(image.Rect(0, 0, s.lay.Width, s.lay.ContentH)) {
					t.Fatalf("bubble %v leaves the area", pl.rect)
				}
			}
		}
		// The snap's mark has text right after it and long lines around:
		// its callout goes to the card. The transcript has room.
		if placed != 1 || len(s.steps[2].callouts) != 1 || !s.steps[1].noted[0] {
			t.Fatalf("zoom %v: %d bubbles placed, snap noted %v", zoom, placed, s.steps[1].noted)
		}
	}
}

// With no free room beside the mark the callout is said in the card, the
// mark pulses, and the caller hears why.
func TestCalloutFallsBackToCard(t *testing.T) {
	steps := storySteps(t)
	geo := *steps[0].Geo
	geo.Redactions = append(append([]image.Rectangle(nil), geo.Redactions...), steps[0].Final.Rect)
	steps[0].Geo = &geo
	steps[0].BeatFX = []BeatFX{{Pin: 1, Callout: true}}
	var warned []string
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1, Warn: func(m string) { warned = append(warned, m) }})
	if err != nil {
		t.Fatal(err)
	}
	st := s.steps[0]
	if len(st.callouts) != 0 || !st.noted[0] || st.fx(0).Callout || st.fx(0).Pin != 1 {
		t.Fatalf("callouts %v noted %v fx %+v", st.callouts, st.noted, st.fx(0))
	}
	if len(warned) != 1 || !strings.Contains(warned[0], "step 1 beat 1") {
		t.Fatalf("warnings = %q", warned)
	}
	// Its mark is in the response, shown only from beat 2: no ring in
	// beat 1, on a box not there yet.
	if !math.IsInf(st.pulseAt[0], 1) {
		t.Errorf("beat 1 rings at %.0f, before its mark is shown", st.pulseAt[0])
	}
	// Alone, the beat lasts until the mark is in: it rings then.
	steps[0].Beats = steps[0].Beats[:1]
	if s, err = newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1}); err != nil {
		t.Fatal(err)
	}
	st = s.steps[0]
	at := st.pulseAt[0]
	if math.IsInf(at, 1) || st.marksAt(at)&2 == 0 {
		t.Fatalf("ring at %.0f with marks %08b", at, st.marksAt(at))
	}
	if f := s.fxAt(st, 0, at+10); f.pulseK < 0 || f.spotK < 0 {
		t.Errorf("no pulse once the mark is in: %+v", f)
	}
}

// A mark's badge sits inside the mark's pane: never on the splitter.
func TestBadgesInsidePane(t *testing.T) {
	steps := storySteps(t)
	// A mark as wide as the request pane, out to its right edge.
	geo := *steps[0].Geo
	p := geo.Panels[0].Body
	geo.Marks = append([]MarkGeom{{Rect: image.Rect(p.Min.X+4, geo.Rows[1].Rect.Min.Y, p.Max.X, geo.Rows[1].Rect.Max.Y)}}, geo.Marks...)
	steps[0].Geo = &geo
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range s.steps {
		r := int(badgeR)
		for i, c := range st.badges {
			pane := st.Geo.Panels[st.Geo.Marks[st.pins[i]].Panel].Body
			if disc := image.Rect(c.X-r, c.Y-r, c.X+r+1, c.Y+r+1); !disc.In(pane) {
				t.Errorf("step %d badge %d at %v leaves its pane %v", st.idx, i+1, c, pane)
			}
		}
	}
}

// A badge never covers the text its own mark boxes: that text is the
// evidence. Badge square ∩ inked pixels inside the mark = ∅.
// The dense case: two marks on stacked lines of JSON in an HTTP pane,
// glyphs all round their corners.
func TestBadgesKeepOffMarkedText(t *testing.T) {
	req := "GET /v1/admin/users HTTP/1.1\nHost: api.example.com\nAccept: application/json"
	res := "HTTP/1.1 200 OK\nContent-Type: application/json\nCache-Control: no-store\n\n[\n" +
		`  {"id": 1, "email": "admin@example.com", "role": "admin"},` + "\n" +
		`  {"id": 2, "email": "ops@example.com", "role": "admin"},` + "\n" +
		`  {"id": 3, "email": "jdoe@example.com", "role": "user"}` + "\n]"
	var imgs [3]*image.NRGBA
	geo := &Geometry{}
	for v := VariantFinal; v <= VariantBlank; v++ {
		cfg := &HTTPConfig{Request: req, Response: res, Mark: []string{`"role": "admin"`}, WrapWidth: 60, Variant: v}
		if v == VariantFinal {
			cfg.Geometry = geo
		}
		var err error
		if imgs[v], err = RenderHTTP(cfg); err != nil {
			t.Fatal(err)
		}
	}
	steps := []StoryStep{{Label: "Effect", Theme: BurpTheme, Final: imgs[0], NoMarks: imgs[1], Blank: imgs[2], Geo: geo, Animate: AnimSend,
		Beats: []string{"Both rows say admin."}}}
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, st := range s.steps {
		r := int(badgeR)
		for i, c := range st.badges {
			box := st.Geo.Marks[st.pins[i]].Rect
			sq := image.Rect(c.X-r, c.Y-r, c.X+r+1, c.Y+r+1)
			checked++
			in := sq.Intersect(box)
			for y := in.Min.Y; y < in.Max.Y; y++ {
				for x := in.Min.X; x < in.Max.X; x++ {
					if st.NoMarks.NRGBAAt(x, y) != st.Blank.NRGBAAt(x, y) {
						t.Fatalf("step %d badge %s at %v covers marked text at %d,%d", st.idx, st.letter(i), c, x, y)
					}
				}
			}
		}
	}
	if checked != 2 {
		t.Fatalf("%d badges placed, want 2", checked)
	}
}

// The zoom keeps the whole marked lines and every mark in view, at no more
// than zoomMax.
func TestZoomKeepsMarkedLines(t *testing.T) {
	steps := storySteps(t)
	for i := range steps {
		steps[i].BeatFX = []BeatFX{{Zoom: true}}
	}
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range s.steps {
		if st.region(0).Empty() {
			continue
		}
		x, y, w, h := s.peak(st, 0)
		if z := float64(s.lay.Width) / w; z > zoomMax+1e-9 || z < 1 {
			t.Errorf("step %d: zoom %.2f", st.idx, z)
		}
		keep := st.lines(0).Add(image.Pt(st.ox, 0))
		view := image.Rect(int(x), int(y), int(x+w)+1, int(y+h)+1)
		if !keep.In(view) {
			t.Errorf("step %d: view %v crops the marked lines %v", st.idx, view, keep)
		}
		for _, m := range st.Geo.Marks {
			if !m.Rect.Add(image.Pt(st.ox, 0)).In(view) {
				t.Errorf("step %d: view %v crops mark %v", st.idx, view, m.Rect)
			}
		}
	}
}

// The top of a zoom window shows a text row whole or not at all, and the
// marked lines stay in view either way.
func TestZoomTopCutsNoRow(t *testing.T) {
	st := &storyStep{StoryStep: StoryStep{Geo: &Geometry{Rows: []RowGeom{
		{Rect: image.Rect(0, 0, 100, 40)}, {Rect: image.Rect(0, 40, 100, 80)},
		{Rect: image.Rect(0, 80, 100, 120)}, {Rect: image.Rect(0, 120, 100, 160)},
	}}}}
	for _, tc := range []struct {
		y, h, keepMin, keepMax, want float64
	}{
		{50, 100, 80, 120, 40}, // up: row 2 whole, the marks still in view
		{50, 75, 80, 120, 80},  // up would drop the marks: leave row 2 out
		{50, 75, 80, 160, 50},  // neither keeps the marks: as it was
		{40, 100, 80, 120, 40}, // on a row edge already
	} {
		if got := st.snapTop(tc.y, tc.h, tc.keepMin, tc.keepMax, 200); got != tc.want {
			t.Errorf("snapTop(%v, h %v, keep %v..%v) = %v, want %v", tc.y, tc.h, tc.keepMin, tc.keepMax, got, tc.want)
		}
	}
	// On the fixture the whole peak view still keeps its marked lines.
	steps := storySteps(t)
	for i := range steps {
		steps[i].BeatFX = []BeatFX{{Zoom: true}}
	}
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range s.steps {
		if st.region(0).Empty() {
			continue
		}
		_, y, _, _ := s.peak(st, 0)
		for _, r := range st.Geo.Rows {
			if top, bot := float64(r.Rect.Min.Y+st.oy), float64(r.Rect.Max.Y+st.oy); !r.Gap && top+0.5 < y && y < bot-0.5 {
				t.Errorf("step %d: the view top %.1f cuts row %v", st.idx, y, r.Rect)
			}
		}
	}
}

// A keyframe stands alone: the step settled, unzoomed and undimmed — every
// evidence pixel no overlay drew is the step's Final pixel — and the card
// holds the beat's text, a callout's included.
func TestKeyframesStandAlone(t *testing.T) {
	steps := storySteps(t)
	steps[0].Beats = []string{"The attacker logs in.", "The server answers with an admin token."}
	steps[0].BeatFX = []BeatFX{{Focus: true, Zoom: true}, {Pin: 1, Callout: true}}
	steps[2].BeatFX = []BeatFX{{Focus: true, Zoom: true}}
	cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 4, HoldMS: 200, LastHoldMS: 200, Keyframes: true}
	g, err := RenderStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Keyframes) != 3 { // one per stage
		t.Fatalf("%d keyframes", len(g.Keyframes))
	}
	for _, k := range g.Keyframes {
		st := s.steps[k.Step]
		mask := image.NewAlpha(k.Image.Rect)
		area := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, s.lay.ContentH))
		s.composeStill(area, st, s.settled(st), mask)
		for y := 0; y < st.Final.Rect.Dy(); y++ {
			for x := 0; x < st.Final.Rect.Dx(); x++ {
				if mask.AlphaAt(x+st.ox, y+st.oy+flowBandH).A != 0 {
					continue
				}
				if got, want := k.Image.NRGBAAt(x+st.ox, y+st.oy+flowBandH), st.Final.NRGBAAt(x, y); got != want {
					t.Fatalf("%s: pixel %d,%d = %v, Final %v", k.Name, x, y, got, want)
				}
			}
		}
		// The card shows text right of the chip.
		top := flowBandH + s.lay.ContentH
		bg := k.Image.NRGBAAt(s.lay.Width-2, top+4)
		ink := 0
		for y := top + 2; y < k.Image.Rect.Dy(); y++ {
			for x := s.lay.NarrX; x < s.lay.Width; x++ {
				if k.Image.NRGBAAt(x, y) != bg {
					ink++
				}
			}
		}
		if ink < 200 {
			t.Errorf("%s: the card is empty (%d px)", k.Name, ink)
		}
	}
}

// The outro's provenance footnote is a muted line at the canvas foot, below
// the recap; without it the card is unchanged.
func TestOutroFootnote(t *testing.T) {
	steps := storySteps(t)
	cards := []CardStage{{Label: "Request", Impact: "write:admin"}, {Label: "Code"}, {Label: "Effect"}}
	frame := func(foot string) *image.NRGBA {
		cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1, Outro: &StoryCard{Stages: cards, Verdict: "Admin", Footnote: foot, Lang: "en"}}
		s, err := newStory(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return s.cardFrame(cfg.Outro, true, 1e6)
	}
	plain, noted := frame(""), frame("Generated with taker vtest · 2026-11-28T00:00:00Z")
	top := plain.Rect.Max.Y
	for y := plain.Rect.Min.Y; y < plain.Rect.Max.Y; y++ {
		for x := plain.Rect.Min.X; x < plain.Rect.Max.X; x++ {
			if plain.NRGBAAt(x, y) != noted.NRGBAAt(x, y) {
				top = min(top, y)
			}
		}
	}
	if top == plain.Rect.Max.Y {
		t.Fatal("the footnote drew nothing")
	}
	if top < plain.Rect.Max.Y-40 {
		t.Errorf("the footnote reaches y=%d, above the canvas foot (%d)", top, plain.Rect.Max.Y)
	}
}

// Under a focus, a badge the beat names is lit and drawn at full strength
// over the dimming, with light around it; the pulse ring stays within
// pulseMax of its mark.
func TestSpotlightKeepsBadges(t *testing.T) {
	steps := storySteps(t)
	steps[0].BeatFX = []BeatFX{{}, {Pin: 1, Focus: true}}
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	st := s.steps[0]
	from, to := st.beatSpan(1)
	f := s.fxAt(st, 1, (from+to)/2)
	if int(f.spotK) != s.spotSteps() {
		t.Fatalf("mid-beat dimming %d of %d", f.spotK, s.spotSteps())
	}
	c := s.settled(st)
	area := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, s.lay.ContentH))
	s.composeContent(area, st, c, nil)
	dst := image.NewNRGBA(area.Rect)
	s.applyFX(dst, area, st, f, narrState{beat: 1}, nil, s.badgesUp(st, c))
	x, y := st.badgeAt(0, zoomView{z: 1})
	fill := dst.NRGBAAt(int(x-badgeR+3), int(y))
	if fill != st.Theme.UI.HighlightBorder {
		t.Errorf("badge fill %v under the dimming, want %v", fill, st.Theme.UI.HighlightBorder)
	}
	r := st.badgeRect(0, zoomView{z: 1})
	for _, p := range []image.Point{{r.Max.X + spotPad - 3, int(y)}, {int(x), r.Min.Y - spotPad + 3}} {
		if !p.In(dst.Rect) || st.region(1).Add(image.Pt(st.ox, 0)).Inset(-spotPad).Overlaps(image.Rectangle{p, p.Add(image.Pt(1, 1))}) {
			continue // not a point only the badge's light reaches
		}
		if got, want := dst.NRGBAAt(p.X, p.Y), area.NRGBAAt(p.X, p.Y); got != want {
			t.Errorf("beside the badge at %v: %v, undimmed %v", p, got, want)
		}
	}
	// The pulse at its widest: nothing drawn past pulseMax+2 of the mark.
	reg := st.region(1).Add(image.Pt(st.ox, 0))
	for k := 0; k <= rippleSteps; k++ {
		f := fxState{beat: 1, pulseK: int16(k)}
		s.applyFX(dst, area, st, f, narrState{beat: 1}, nil, 0)
		out := reg.Inset(-(pulseMax + 3))
		for yy := out.Min.Y; yy < out.Max.Y; yy++ {
			for _, xx := range []int{out.Min.X - 1, out.Max.X} {
				if p := image.Pt(xx, yy); p.In(dst.Rect) && dst.NRGBAAt(xx, yy) != area.NRGBAAt(xx, yy) {
					t.Fatalf("pulse step %d draws at %v, past %d px of the mark", k, p, pulseMax)
				}
			}
		}
	}
}

// With an outro verdict, the last step's last beat is the climax: at its
// peak the band's last node turns red and stays red while the view eases
// back to the settled step. The verdict is never
// drawn over the evidence: no step frame changes with the verdict's text,
// and the outro shows it only once its rows are in, at least as large as
// they are.
func TestClimax(t *testing.T) {
	steps := storySteps(t)
	steps[2].BeatFX = []BeatFX{{Focus: true, Zoom: true}}
	outro := &StoryCard{Lang: "en", Verdict: "Impact: admin takeover", Stages: []CardStage{{Label: "Request"}, {Label: "Code"}, {Label: "Effect"}}}
	cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 4, HoldMS: 200, LastHoldMS: 1500, Outro: outro}
	s, err := newStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	st := s.steps[2]
	if s.climax == nil || s.climax.beat != 0 {
		t.Fatalf("climax %+v", s.climax)
	}
	if at := s.fxAt(st, 0, s.climaxPeak(st, 0)+1); int(at.zoomK) != s.zoomSteps() || int(at.spotK) != s.spotSteps() {
		t.Errorf("at the peak: %+v, want the zoom and the spotlight all the way in", at)
	}
	end := s.fxAt(st, 0, st.dur-1)
	if end.zoomK != 0 || end.spotK != 0 || int(end.hot) != rippleSteps {
		t.Errorf("at the step's end: %+v, want the view settled and the red still in", end)
	}
	if before := s.fxAt(st, 0, s.climaxPeak(st, 0)-1); before.hot != -1 {
		t.Errorf("the climax starts before the peak: %+v", before)
	}
	// Every step frame below the band, with and without the verdict.
	below := func(cfg *StoryConfig) (frames [][]byte, peak *image.NRGBA) {
		cfg.observe = func(img *image.NRGBA, _ *image.Alpha, fi frameInfo) {
			if fi.step >= 0 && !fi.transition {
				frames = append(frames, slices.Clone(img.Pix[flowBandH*img.Stride:]))
				if fi.step == 2 {
					peak = cloneNRGBA(img)
				}
			}
		}
		s, _ := newStory(cfg)
		s.run(gifSink{newFrameSink(s.lay.Width, s.lay.Height)})
		return frames, peak
	}
	with, peak := below(cfg)
	other := *cfg
	other.Outro = &StoryCard{Lang: "en", Stages: outro.Stages, Verdict: "Impact: a different and much longer verdict"}
	without, _ := below(&other)
	if peak == nil {
		t.Fatal("no frame of the last step")
	}
	if len(with) != len(without) {
		t.Fatalf("%d step frames with one verdict, %d with another", len(with), len(without))
	}
	for i := range with {
		if !bytes.Equal(with[i], without[i]) {
			t.Fatalf("step frame %d: the verdict draws over the evidence or the narration", i)
		}
	}
	j := s.lastStage(2)
	if got := peak.NRGBAAt(s.f.band.cx[j]-flowCircleR+3, s.f.band.cy); got != s.danger() {
		t.Errorf("the last node is %v at the peak, want %v", got, s.danger())
	}
	// On the outro: no verdict until the last row is in, then the verdict
	// in a face no smaller than the rows'.
	if s.verdictSprite(outro.Verdict).Rect.Dy() < s.cards.row.lineH+16 {
		t.Error("the verdict is smaller than the rows")
	}
	red := func(fr *image.NRGBA) bool {
		for y := flowBandH; y < fr.Rect.Dy()-s.lay.FootH; y++ {
			for x := 0; x < fr.Rect.Dx(); x++ {
				if fr.NRGBAAt(x, y) == s.danger() {
					return true
				}
			}
		}
		return false
	}
	rowsIn := float64(len(outro.Stages)-1)*cardStagger + cardFadeMS
	if s.verdictInMS(outro) < rowsIn {
		t.Errorf("the verdict starts at %.0f ms, before the rows are in at %.0f", s.verdictInMS(outro), rowsIn)
	}
	if red(s.cardFrame(outro, true, 0)) || red(s.cardFrame(outro, true, s.verdictInMS(outro)/cfg.Speed)) {
		t.Error("the verdict shows before the rows are in")
	}
	if !red(s.cardFrame(outro, true, 1e6)) {
		t.Error("no verdict on the settled outro")
	}
	// No outro, no climax: the zoom eases back out.
	cfg.Outro = nil
	s, _ = newStory(cfg)
	if s.climax != nil {
		t.Error("a climax without an outro")
	}
	if f := s.fxAt(s.steps[2], 0, s.steps[2].dur-1); f.zoomK != 0 || f.hot != -1 {
		t.Errorf("without an outro the zoom is held: %+v", f)
	}
}

// A split step keeps one still per stage, named after it: the request as it
// was before the response arrived, with no response row drawn, then the
// whole exchange; each lists the beats of its stage, and none repeats.
func TestStageKeyframes(t *testing.T) {
	steps := storySteps(t)
	steps[0].Labels = []string{"Petición", "Respuesta"}
	steps[0].Lang = "es"
	cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 4, HoldMS: 200, LastHoldMS: 200, Keyframes: true}
	g, err := RenderStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	st := s.steps[0]
	if !st.split {
		t.Fatal("step 0 is not split")
	}
	if len(g.Keyframes) != 4 {
		t.Fatalf("%d keyframes", len(g.Keyframes))
	}
	req, res := g.Keyframes[0], g.Keyframes[1]
	if req.Name != "paso1-peticion" || res.Name != "paso2-respuesta" || req.Stage != 0 || res.Stage != 1 {
		t.Fatalf("names %q %q, stages %d %d", req.Name, res.Name, req.Stage, res.Stage)
	}
	if req.AtMS >= res.AtMS {
		t.Errorf("the request still is kept at %d ms, after the response's %d ms", req.AtMS, res.AtMS)
	}
	var all []int
	for _, k := range g.Keyframes[:2] {
		all = append(all, k.Beats...)
	}
	if !slices.Equal(all, []int{0, 1}) {
		t.Errorf("beats of the two stages = %v", all)
	}
	seen := map[string]bool{}
	for _, k := range g.Keyframes {
		if seen[k.Name] {
			t.Errorf("%s twice", k.Name)
		}
		seen[k.Name] = true
	}
	// Response rows: blank in the request's still, the render's in the
	// response's.
	drawn := func(k Keyframe) (blank, final int) {
		for _, r := range st.Geo.Rows {
			if r.Panel == 0 { // the request's pane
				continue
			}
			for y := r.Rect.Min.Y; y < r.Rect.Max.Y; y++ {
				for x := r.Rect.Min.X; x < r.Rect.Max.X; x++ {
					got, b, f := k.Image.NRGBAAt(x+st.ox, y+st.oy+flowBandH), st.Blank.NRGBAAt(x, y), st.Final.NRGBAAt(x, y)
					if b == f {
						continue
					}
					if got == b {
						blank++
					}
					if got == f {
						final++
					}
				}
			}
		}
		return
	}
	if b, f := drawn(req); f != 0 || b == 0 {
		t.Errorf("request still: %d response px drawn, %d blank", f, b)
	}
	if b, f := drawn(res); f == 0 || b > f/10 {
		t.Errorf("response still: %d response px drawn, %d blank", f, b)
	}
}

// With a stamp every frame, card and key frame ends in the same strip; the
// canvas grows by it, and without one nothing is added.
func TestStamp(t *testing.T) {
	steps := storySteps(t)
	cards := []CardStage{{Label: "Request"}, {Label: "Code"}, {Label: "Effect"}}
	cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Transition: TransitionSlide, Speed: 4, HoldMS: 200, LastHoldMS: 200,
		Keyframes: true, Stamp: "Replay of a captured exchange", Intro: &StoryCard{Title: "T", Stages: cards}, Outro: &StoryCard{Stages: cards}}
	plain, err := LayoutStory(steps)
	if err != nil {
		t.Fatal(err)
	}
	var foot *image.NRGBA
	frames := 0
	strip := func(img *image.NRGBA) *image.NRGBA {
		r := image.Rect(0, img.Rect.Dy()-StampH(), img.Rect.Dx(), img.Rect.Dy())
		return img.SubImage(r).(*image.NRGBA)
	}
	same := func(a, b *image.NRGBA) bool {
		for y := 0; y < a.Rect.Dy(); y++ {
			for x := 0; x < a.Rect.Dx(); x++ {
				if a.NRGBAAt(a.Rect.Min.X+x, a.Rect.Min.Y+y) != b.NRGBAAt(b.Rect.Min.X+x, b.Rect.Min.Y+y) {
					return false
				}
			}
		}
		return true
	}
	cfg.observe = func(fr *image.NRGBA, _ *image.Alpha, info frameInfo) {
		frames++
		if fr.Rect.Dy() != plain.Height+StampH() {
			t.Fatalf("frame height %d, want %d", fr.Rect.Dy(), plain.Height+StampH())
		}
		s := strip(fr)
		if foot == nil {
			foot = cloneNRGBA(s)
			return
		}
		if !same(foot, s) {
			for y := 0; y < s.Rect.Dy(); y++ {
				for x := 0; x < s.Rect.Dx(); x++ {
					if foot.NRGBAAt(x, foot.Rect.Min.Y+y) != s.NRGBAAt(x, s.Rect.Min.Y+y) {
						t.Fatalf("frame %d (%+v): the stamp's strip changed at %d,%d", frames, info, x, y)
					}
				}
			}
		}
	}
	g, err := RenderStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ink := 0
	for y := foot.Rect.Min.Y; y < foot.Rect.Max.Y; y++ {
		for x := foot.Rect.Dx() / 2; x < foot.Rect.Dx(); x++ {
			if foot.NRGBAAt(x, y) != foot.NRGBAAt(foot.Rect.Dx()-1, y) {
				ink++
			}
		}
	}
	if ink < 100 {
		t.Errorf("the stamp draws %d px", ink)
	}
	for _, k := range g.Keyframes {
		if !same(foot, strip(k.Image)) {
			t.Errorf("%s: no stamp at its foot", k.Name)
		}
	}
}

// A tagged box is drawn over every pixel of the render's box once its row
// shows, through the overlay, with its tag inside; no black of the render's
// box is left. A tagged narration box is no black box either.
func TestRedactTagBoxes(t *testing.T) {
	steps := storySteps(t)
	st := &steps[0]
	if len(st.Geo.Redactions) == 0 {
		t.Fatal("step 0 has no boxes")
	}
	for _, r := range st.Geo.Redactions {
		st.Tags = append(st.Tags, BoxTag{Rect: r, Tag: "S1"})
	}
	st.Beats[0] = "The password is " + string(RedactRune) + string(TagRune(1)) + "."
	black := color.NRGBA{0, 0, 0, 0xff}
	cfg := &StoryConfig{Steps: steps[:1], Theme: DefaultTheme, Speed: 4, HoldMS: 200, LastHoldMS: 200}
	var last *image.NRGBA
	var lastMask *image.Alpha
	cfg.observe = func(fr *image.NRGBA, mask *image.Alpha, info frameInfo) {
		if info.step == 0 && !info.transition {
			last, lastMask = cloneNRGBA(fr), mask
		}
	}
	if _, err := RenderStory(cfg); err != nil {
		t.Fatal(err)
	}
	ox := (last.Rect.Dx() - st.Final.Rect.Dx()) / 2
	fill, _, text := tagColors(false)
	for _, r := range st.Geo.Redactions {
		inked := 0
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				fx, fy := x+ox, y+flowBandH
				got := last.NRGBAAt(fx, fy)
				if got == black || lastMask.AlphaAt(fx, fy).A == 0 {
					t.Fatalf("box %v: pixel %d,%d = %v, mask %d", r, x, y, got, lastMask.AlphaAt(fx, fy).A)
				}
				if luminance(got) > (luminance(fill)+luminance(text))/2 {
					inked++
				}
			}
		}
		if r.Dx() > 60 && inked == 0 {
			t.Errorf("box %v: no tag in it", r)
		}
	}
	// The narration card: no black at all, the tagged box drawn instead.
	top := flowBandH + storyLayoutOf(t, steps[:1]).ContentH
	for y := top; y < last.Rect.Dy(); y++ {
		for x := 0; x < last.Rect.Dx(); x++ {
			if last.NRGBAAt(x, y) == black {
				t.Fatalf("narration pixel %d,%d is black", x, y)
			}
		}
	}
}

func storyLayoutOf(t *testing.T, steps []StoryStep) StoryLayout {
	lay, err := LayoutStory(steps)
	if err != nil {
		t.Fatal(err)
	}
	return lay
}

// TestLegibleSizes keeps every text a flow draws at least ~9px tall when
// the example's 2098px canvas is shown 1000px wide.
func TestLegibleSizes(t *testing.T) {
	const canvas, shown, minPx = 2098.0, 1000.0, 9.0
	for name, pt := range map[string]float64{
		"narration": narrSizePt, "chip": chipSizePt, "callout": calloutSizePt,
		"badge": badgeSizePt, "band": bandSizePt, "redact": redactSizePt,
		"stamp": stampSizePt, "card title": cardTitlePt, "card summary": cardSummaryPt,
		"card row": cardRowPt, "card kicker": cardKickerPt, "pane ui": uiSizePt,
	} {
		if px := pt * fontDPI / 72 * shown / canvas; px < minPx {
			t.Errorf("%s: %.1fpt shows at %.1fpx, want >= %.0fpx", name, pt, px, minPx)
		}
	}
	if bandSizePt != 13 || redactSizePt != 11 || 2*badgeR != 28 {
		t.Errorf("band %.0fpt, redaction badge %.0fpt, mark badge %.0fpx; want 13, 11, 28", bandSizePt, redactSizePt, 2*badgeR)
	}
}

// TestInsetCard sets a windowless render in a card: cardMargin of surface
// around it, its corners rounded off and a shadow below, all chrome; a
// window render only gets the shadow.
func TestInsetCard(t *testing.T) {
	steps := storySteps(t)
	steps[0].Card = true
	lay, err := LayoutStory(steps)
	if err != nil {
		t.Fatal(err)
	}
	if want := steps[0].Final.Rect.Dx() + 2*cardMargin; lay.Width != want {
		t.Fatalf("width %d, want %d", lay.Width, want)
	}
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme})
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for i, st := range s.steps[:3:3] {
		area := image.NewNRGBA(image.Rect(0, 0, lay.Width, lay.ContentH))
		mask := image.NewAlpha(image.Rect(0, 0, lay.Width, lay.Height))
		s.composeStill(area, st, s.settled(st), mask)
		r := st.Final.Rect.Add(st.off())
		if st.Card {
			if st.oy < cardMargin || r.Min.X != cardMargin {
				t.Fatalf("step %d at %v, want a margin of %dpx or more", i, r.Min, cardMargin)
			}
			// The corner pixel is the shaded surface, not the render.
			if got := area.NRGBAAt(r.Min.X, r.Min.Y); luminance(got) > luminance(s.ui.ChromeBg) || mask.AlphaAt(r.Min.X, r.Min.Y+flowBandH).A == 0 {
				t.Errorf("step %d: corner %v, masked %v", i, got, mask.AlphaAt(r.Min.X, r.Min.Y+flowBandH).A != 0)
			}
		} else if st.Geo != nil && !st.Geo.Window.Empty() && !st.Geo.Shadow {
			r = st.Geo.Window.Add(st.off())
		} else {
			continue
		}
		// Below the card, the surface is shaded and the pixels are chrome.
		checked++
		x, y := (r.Min.X+r.Max.X)/2, r.Max.Y+cardShadowY/2
		if got := area.NRGBAAt(x, y); luminance(got) >= luminance(s.ui.ChromeBg) || mask.AlphaAt(x, y+flowBandH).A == 0 {
			t.Errorf("step %d: no shadow under the card at (%d,%d): %v", i, x, y, got)
		}
	}
	if checked < 2 {
		t.Errorf("%d cards checked, want the HTTP card and a window", checked)
	}
}

// TestLightVeil dims a light flow toward its own surface, never black.
func TestLightVeil(t *testing.T) {
	steps := storySteps(t)
	light := *DefaultTheme
	ui := light.UI
	ui.ChromeBg = rgb(0xf6, 0xf8, 0xfa)
	light.UI = ui
	steps[2].BeatFX = []BeatFX{{Focus: true}}
	steps[2].Theme = &light
	lay, err := LayoutStory(steps)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newStory(&StoryConfig{Steps: steps, Theme: &light})
	if err != nil {
		t.Fatal(err)
	}
	st := s.steps[2]
	area := image.NewNRGBA(image.Rect(0, 0, lay.Width, lay.ContentH))
	s.composeContent(area, st, s.settled(st), nil)
	dst := image.NewNRGBA(area.Rect)
	s.applyFX(dst, area, st, fxState{beat: 0, spotK: int16(s.spotSteps()), pulseK: -1, hot: -1}, narrState{}, nil, 0)
	// A surface pixel far from the mark: 55% of the way to the surface, which
	// it already is.
	if got := dst.NRGBAAt(2, 2); got != ui.ChromeBg {
		t.Errorf("surface under the veil is %v, want %v", got, ui.ChromeBg)
	}
}

// TestFaderNoTextOverText: a fade keeps what both scenes share, sends what
// differs through the row's surface, and never mixes the old and the new.
func TestFaderNoTextOverText(t *testing.T) {
	bg, old, nu := rgb(10, 10, 10), rgb(200, 0, 0), rgb(0, 0, 200)
	a, b := image.NewNRGBA(image.Rect(0, 0, 8, 40)), image.NewNRGBA(image.Rect(0, 0, 8, 40))
	for y := range 40 {
		for x := range 8 {
			a.SetNRGBA(x, y, bg)
			b.SetNRGBA(x, y, bg)
		}
		a.SetNRGBA(1, y, old) // a glyph that leaves
		b.SetNRGBA(1, y, nu)  // and the one that takes its place
		a.SetNRGBA(5, y, old) // a glyph both scenes have
		b.SetNRGBA(5, y, old)
	}
	f := newFader(a, b)
	if got := f.at(0, 0); !bytes.Equal(got.Pix, a.Pix) {
		t.Error("at 0 the frame is not the old scene")
	}
	if got := f.at(1, 0); !bytes.Equal(got.Pix, b.Pix) {
		t.Error("at 1 the frame is not the new scene")
	}
	for k := 1; k < 20; k++ {
		got := f.at(float64(k)/20, 0)
		if c := got.NRGBAAt(5, 7); c != old {
			t.Fatalf("u=%.2f: a shared glyph moved to %v", float64(k)/20, c)
		}
		if c := got.NRGBAAt(1, 7); c.R > 10 && c.B > 10 {
			t.Fatalf("u=%.2f: %v mixes the old glyph and the new", float64(k)/20, c)
		}
	}
	if c := f.at(0.5, 0).NRGBAAt(1, 7); c != bg {
		t.Errorf("halfway the changed pixel is %v, want the surface %v", c, bg)
	}
	// Rising, b's first row fills above it.
	if c := f.at(1, storyRisePx).NRGBAAt(1, 0); c != nu {
		t.Errorf("above the risen scene %v, want its first row %v", c, nu)
	}
}

// A shifted glyph can coincide with the old one at isolated pixels. Those
// accidents are not structure: halfway through the fade every changed pixel
// has reached the surface, with no bright confetti left behind.
func TestFaderNoConfettiOnShiftedGlyph(t *testing.T) {
	bg, ink := rgb(10, 10, 10), rgb(235, 235, 235)
	a, b := image.NewNRGBA(image.Rect(0, 0, 24, 24)), image.NewNRGBA(image.Rect(0, 0, 24, 24))
	for y := range 24 {
		for x := range 24 {
			a.SetNRGBA(x, y, bg)
			b.SetNRGBA(x, y, bg)
		}
	}
	for _, p := range []image.Point{{8, 8}, {9, 8}, {8, 9}, {9, 9}} {
		a.SetNRGBA(p.X, p.Y, ink)
	}
	for _, p := range []image.Point{{9, 9}, {10, 9}, {9, 10}, {10, 10}} {
		b.SetNRGBA(p.X, p.Y, ink)
	}
	if a.NRGBAAt(9, 9) != b.NRGBAAt(9, 9) {
		t.Fatal("the fixture's shapes do not overlap")
	}
	mid := newFader(a, b).at(0.5, 0)
	for y := range 24 {
		for x := range 24 {
			if got := mid.NRGBAAt(x, y); got != bg {
				t.Fatalf("pixel %d,%d is %v, want the surface %v", x, y, got, bg)
			}
		}
	}
}

// A zoom scaled in horizontal bands is exactly the zoom CatmullRom draws in
// one pass: parallelizing the resampler never changes a pixel.
func TestParallelTransformMatchesSingleThreaded(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 320, 260))
	for i := range src.Pix {
		src.Pix[i] = byte((i*37 + i/13) % 251)
	}
	for i := 3; i < len(src.Pix); i += 4 {
		src.Pix[i] = 0xff
	}
	aff := f64.Aff3{1.31, 0, -23.7, 0, 1.31, -31.2}
	want := image.NewNRGBA(image.Rect(0, 0, 320, 260))
	draw.CatmullRom.Transform(want, aff, src, src.Rect, draw.Src, nil)
	got := image.NewNRGBA(image.Rect(0, 0, 320, 260))
	parallelTransform(got, src, aff)
	if !bytes.Equal(got.Pix, want.Pix) {
		t.Fatal("banded CatmullRom transform differs from the single-threaded transform")
	}
}

// TestZoomStopsAtTheStep: a step shorter than the area zooms without the
// empty surface under it in view.
func TestZoomStopsAtTheStep(t *testing.T) {
	steps := storySteps(t)
	steps[0].Card = true
	steps[2].BeatFX = []BeatFX{{Zoom: true}}
	// One mark on the step's last text row: a view centred on it would
	// reach under the step.
	geo := *steps[2].Geo
	last := geo.Rows[len(geo.Rows)-1].Rect
	geo.Marks = []MarkGeom{{Rect: image.Rect(last.Min.X, last.Min.Y, last.Min.X+200, last.Max.Y)}}
	steps[2].Geo = &geo
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme})
	if err != nil {
		t.Fatal(err)
	}
	st := s.steps[2]
	bottom := float64(st.oy + st.Final.Rect.Dy() + st.oy/2)
	if bottom >= float64(s.lay.ContentH) {
		t.Skipf("the step fills the area (%v of %d)", bottom, s.lay.ContentH)
	}
	_, y, _, h := s.peak(st, 0)
	if y+h > bottom+0.5 && y > 0 {
		t.Errorf("the zoom shows %v..%v, past the step's bottom %v", y, y+h, bottom)
	}
}

// The band counts the values hidden, by name: one value wrapped over two
// boxes is one. Untagged boxes are counted as regions.
func TestStepRedactLabel(t *testing.T) {
	two := []BoxTag{{Tag: "S1"}, {Tag: "S2"}, {Tag: "S2"}}
	for _, c := range []struct {
		st   StoryStep
		want string
	}{
		{StoryStep{Lang: "es", Redactions: 3, Tags: two}, "2 valores redactados: S1, S2"},
		{StoryStep{Lang: "en", Redactions: 2, Tags: two[1:]}, "1 value redacted: S2"},
		{StoryStep{Lang: "en", Redactions: 4, Tags: []BoxTag{{Tag: "S1"}, {Tag: "S2"}, {Tag: "S3"}, {Tag: "S4"}}}, "4 values redacted"},
		{StoryStep{Lang: "es", Redactions: 2}, "2 regiones redactadas"},
		{StoryStep{Lang: "en", Redactions: 3, Tags: two[:2]}, "3 regions redacted"},
	} {
		if got := stepRedactLabel(&c.st); got != c.want {
			t.Errorf("stepRedactLabel(%+v) = %q, want %q", c.st, got, c.want)
		}
	}
}

// Every key frame is a frame of the video: the canvas's size, and pixel for
// pixel one of the frames played, a stage's or a card's. A stage's is its
// last settled frame: no zoom, dimming or bubble, with its narration.
func TestKeyframesAreVideoFrames(t *testing.T) {
	steps := storySteps(t)
	steps[0].Labels = []string{"Request", "Response"}
	steps[0].BeatFX = []BeatFX{{}, {Pin: 1, Callout: true}}
	steps[2].BeatFX = []BeatFX{{Focus: true, Zoom: true}}
	EvenHeights(steps) // flows even their steps before playing them
	cards := []CardStage{{Label: "Request"}, {Label: "Response"}, {Label: "Code"}, {Label: "Effect"}}
	probe, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 3})
	if err != nil {
		t.Fatal(err)
	}
	framed := map[int]bool{}
	for _, st := range probe.steps {
		framed[st.idx] = probe.baseView(st).z > 1
	}
	for _, verdict := range []string{"", "Impact: admin takeover"} {
		cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Transition: TransitionFade, Speed: 3, HoldMS: 200, LastHoldMS: 600,
			Keyframes: true, Stamp: "Replay", Intro: &StoryCard{Title: "T", Stages: cards},
			Outro: &StoryCard{Lang: "en", Stages: cards, Verdict: verdict}}
		played := map[[32]byte]bool{}
		var w, h int
		cfg.observe = func(fr *image.NRGBA, _ *image.Alpha, _ frameInfo) {
			w, h = fr.Rect.Dx(), fr.Rect.Dy()
			played[sha256.Sum256(fr.Pix)] = true
		}
		g, err := RenderStory(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if len(g.Keyframes) != len(cards)+2 {
			t.Fatalf("%d keyframes, want %d", len(g.Keyframes), len(cards)+2)
		}
		for _, k := range g.Keyframes {
			if k.Image.Rect.Dx() != w || k.Image.Rect.Dy() != h {
				t.Errorf("verdict %q: %s is %v, the video %dx%d", verdict, k.Name, k.Image.Rect.Size(), w, h)
			}
			// A step framed closer by fitView has its key frame deliberately
			// rendered flat at evidence resolution; it is not a scaled video
			// frame by design. Everything else must be pixel-exact playback.
			if framed[k.Step] {
				continue
			}
			if !played[sha256.Sum256(k.Image.Pix)] {
				t.Errorf("verdict %q: %s (at %d ms) is no frame of the video", verdict, k.Name, k.AtMS)
			}
		}
	}
}

// A stage's settled rest, where its key frame is taken, shows the beat fully
// typed and no caret, on the last step too, where the caret used to blink
// to the end so the stage never settled.
func TestSettledBeatHasNoCaret(t *testing.T) {
	steps := storySteps(t)
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 3, HoldMS: 200, LastHoldMS: 3000})
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, st := range s.steps {
		for b := range st.beatAt {
			settle := s.settleMS(st, b)
			if settle == 0 {
				continue
			}
			_, to := st.beatSpan(b)
			for _, at := range []float64{to - settle, to - 1} {
				n := s.narrAt(st, at)
				if n.beat != b || n.chars < st.chars(b) || n.caret {
					t.Errorf("step %d beat %d at %.0f ms (rest from %.0f): %+v, want beat typed, no caret", st.idx, b, at, to-settle, n)
				}
			}
			checked++
		}
	}
	if checked < len(s.steps) {
		t.Fatalf("checked %d settled beats over %d steps", checked, len(s.steps))
	}
}

// The resting intro names its stages once: in the card's own chips. The
// stepper shelf above stays bare until they lift off and land as the band.
func TestIntroBandBareBeforeChipsFly(t *testing.T) {
	steps := storySteps(t)
	steps[0].Labels = []string{"Request", "Response"}
	cards := []CardStage{{Label: "Request"}, {Label: "Response"}, {Label: "Code"}, {Label: "Effect"}}
	intro := &StoryCard{Title: "Token", Stages: cards}
	cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Transition: TransitionFade, Intro: intro}
	s, err := newStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !s.flies(intro) {
		t.Fatal("the fixture's intro chips do not fly")
	}
	dur := s.cardMS(intro, false)
	flyAt := dur - introFlyMS/s.speed
	rest := s.cardFrame(intro, false, flyAt-1)
	for y := 0; y < flowBandH; y++ {
		want := s.f.pal.bg
		if y >= flowBandH-flowTrackH {
			want = s.f.pal.track
		}
		for x := 0; x < rest.Rect.Dx(); x++ {
			if got := rest.NRGBAAt(x, y); got != want {
				t.Fatalf("resting band pixel %d,%d is %v, want bare %v", x, y, got, want)
			}
		}
	}
	landed := s.cardFrame(intro, false, dur)
	if bytes.Equal(rest.Pix[:flowBandH*rest.Stride], landed.Pix[:flowBandH*landed.Stride]) {
		t.Error("the stepper never arrives once the chips land")
	}
}

// On a split send, the request stage's key frame is the clean settled
// request before Send is pressed: never the live Enviando…/Sending… frame.
func TestSplitRequestKeyframeBeforeSend(t *testing.T) {
	steps := storySteps(t)
	steps[0].Labels = []string{"Petición", "Respuesta"}
	steps[0].Beats[0] = "La petición lleva la condición en customerId."
	steps[0].BeatFX = []BeatFX{{Pin: 1}, {}}
	cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1.35, HoldMS: 200, LastHoldMS: 300, Keyframes: true}
	g, err := RenderStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Steps) == 0 || len(g.Keyframes) == 0 {
		t.Fatalf("steps %d keyframes %d", len(g.Steps), len(g.Keyframes))
	}
	sendStart := -1
	for _, ph := range g.Steps[0].Phases {
		if ph.Name == "send" {
			sendStart = ph.StartMS
			break
		}
	}
	if sendStart < 0 {
		t.Fatal("the split step has no send phase")
	}
	key := g.Keyframes[0]
	if key.Step != 0 || key.Stage != 0 {
		t.Fatalf("first keyframe is step %d stage %d", key.Step, key.Stage)
	}
	if key.AtMS >= sendStart {
		t.Errorf("request keyframe at %d ms, send starts at %d ms", key.AtMS, sendStart)
	}
	s, err := newStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	st := s.steps[0]
	at := float64(key.AtMS - g.Steps[0].StartMS)
	n := s.narrAt(st, at)
	if n.beat != 0 || n.chars < st.chars(0) || n.caret {
		t.Errorf("at keyframe: beat %d typed %d/%d caret %v", n.beat, n.chars, st.chars(0), n.caret)
	}
	phase := ""
	for _, ph := range st.phases {
		if at >= ph.start && at < ph.start+ph.dur {
			phase = ph.name
		}
	}
	if phase == "send" {
		t.Error("the request keyframe shows the sending spinner")
	}
}

// The card shows a badge for each mark a beat cites: its pin, or every
// mark when it focuses or zooms, none past maxCardBadges; the text wraps
// after them.
func TestCardCites(t *testing.T) {
	steps := storySteps(t)
	st := steps[0]
	g := *st.Geo
	g.Marks = append(slices.Clone(g.Marks), g.Marks[g.Pinnable()[0]])
	st.Geo = &g
	n := len(st.Geo.Pinnable())
	if n < 2 || n > maxCardBadges {
		t.Fatalf("fixture has %d pinnable marks", n)
	}
	st.BeatFX = []BeatFX{{}, {Pin: 1}}
	if st.cardCites(0) != 0 || st.cardCites(1) != 1 {
		t.Errorf("plain %d, pinned %d", st.cardCites(0), st.cardCites(1))
	}
	st.BeatFX = []BeatFX{{Focus: true}, {Zoom: true}}
	if st.cardCites(0) != n || st.cardCites(1) != n {
		t.Errorf("focus %d, zoom %d, want %d", st.cardCites(0), st.cardCites(1), n)
	}
	f, err := storyFontsFor()
	if err != nil {
		t.Fatal(err)
	}
	for len(g.Marks) <= maxCardBadges+1 {
		g.Marks = append(g.Marks, g.Marks[g.Pinnable()[0]])
	}
	if st.cardCites(0) != 0 {
		t.Errorf("%d marks: %d badges, want none past %d", len(g.Pinnable()), st.cardCites(0), maxCardBadges)
	}
	if f.badgesW(2) <= f.badgesW(1) || f.badgesW(0) != 0 || f.badgesW(1) != f.pinW() {
		t.Errorf("badgesW 0,1,2: %d %d %d", f.badgesW(0), f.badgesW(1), f.badgesW(2))
	}
	text := "a b c d e f g h i j k l m n o p q r s t u v w x y z a b c d e f g h i j k l m n o p q r s t u v w x y z"
	maxW := f.narr.width(text, false) / 2
	for k := 0; k <= 2; k++ {
		for _, l := range f.lines(text, maxW, false, k) {
			if w := f.narr.width(l, false); w > maxW-f.badgesW(k) {
				t.Errorf("%d badges: %q is %d wide, room %d", k, l, w, maxW-f.badgesW(k))
			}
		}
	}
}

// An empty response pane says why: not sent, then waiting; once the
// status is in, or a response row shows, it says nothing.
func TestWaitingNote(t *testing.T) {
	steps := storySteps(t)
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	st := s.steps[0]
	rp := st.responsePanel()
	if rp < 0 {
		t.Fatal("fixture step 0 has no response pane")
	}
	firstResp := -1
	for i, r := range st.order {
		if st.Geo.Rows[r].Panel == rp {
			firstResp = i
			break
		}
	}
	inked := func(c contentState) bool {
		img := image.NewNRGBA(st.Blank.Rect)
		copy(img.Pix, st.Blank.Pix)
		s.drawWaiting(overlay{img: img}, st, c)
		return !bytes.Equal(img.Pix, st.Blank.Pix)
	}
	for _, tc := range []struct {
		c    contentState
		want bool
	}{
		{contentState{done: firstResp}, true},
		{contentState{done: firstResp, chip: 1}, true},
		{contentState{done: firstResp, chip: 2}, false},
		{contentState{done: firstResp, partial: 1, chip: 1}, false},
		{contentState{done: firstResp + 1, chip: 1}, false},
	} {
		if got := inked(tc.c); got != tc.want {
			t.Errorf("%+v: drew %v, want %v", tc.c, got, tc.want)
		}
	}
	if chipText(st, true, -1) == "" {
		t.Fatal("no chip text")
	}
}

// Between a split step's stages, before the new stage speaks, the card
// shows the last beat muted, never blank.
func TestNarrationNeverBlankBetweenStages(t *testing.T) {
	steps := storySteps(t)
	steps[0].Labels = []string{"Request", "Response"}
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	st := s.steps[0]
	if st.beatStage[0] != 0 {
		t.Fatalf("beat 0 in stage %d", st.beatStage[0])
	}
	draw := func(n narrState) *image.NRGBA {
		buf := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, s.lay.Height))
		s.drawNarration(buf, st, n, contentState{bandK: arrowSteps}, false)
		return buf
	}
	blank, gap := draw(narrState{beat: -1}), draw(narrState{beat: 0, chars: 3, caret: true, caretA: 230})
	if bytes.Equal(blank.Pix, gap.Pix) {
		t.Fatal("the card is blank between the stages")
	}
	// Muted: no pixel of the text as strong as the beat drawn in its own stage.
	own := image.NewNRGBA(blank.Rect)
	s.drawNarration(own, st, narrState{beat: 0, chars: math.MaxInt}, contentState{}, false)
	top := flowBandH + s.lay.ContentH
	peak := func(img *image.NRGBA) uint8 {
		m := uint8(0)
		for y := top; y < img.Rect.Max.Y; y++ {
			for x := s.lay.NarrX; x < img.Rect.Max.X; x++ {
				m = max(m, img.NRGBAAt(x, y).G)
			}
		}
		return m
	}
	if peak(gap) >= peak(own) {
		t.Errorf("gap text peaks at %d, its own stage at %d: not muted", peak(gap), peak(own))
	}
}

// TestFindCarry: the box that flies is the first value the next step
// sends that the step before showed; none when they share no value.
func TestFindCarry(t *testing.T) {
	a := &storyStep{StoryStep: StoryStep{Tags: []BoxTag{
		{Rect: image.Rect(0, 0, 10, 10), Tag: "S1"},
		{Rect: image.Rect(0, 20, 10, 30), Tag: "S2"},
	}}}
	b := &storyStep{StoryStep: StoryStep{Tags: []BoxTag{
		{Rect: image.Rect(5, 5, 15, 15), Tag: "S3"},
		{Rect: image.Rect(50, 50, 60, 60), Tag: "S2"},
	}}}
	c := findCarry(a, b)
	if c == nil || c.tag != "S2" || c.from != a.Tags[1].Rect || c.to != b.Tags[1].Rect {
		t.Fatalf("carry = %+v, want S2 from %v to %v", c, a.Tags[1].Rect, b.Tags[1].Rect)
	}
	b.Tags = b.Tags[:1]
	if c := findCarry(a, b); c != nil {
		t.Errorf("no shared value, carry = %+v", c)
	}
	a.Tags[0].Tag, b.Tags[0].Tag = "", ""
	if c := findCarry(a, b); c != nil {
		t.Errorf("untagged boxes carry %+v", c)
	}
}

// TestPulseWaitsForMarks: a beat's ring plays only once every panel its
// marks are in shows them, never on a box still to come.
func TestPulseWaitsForMarks(t *testing.T) {
	steps := storySteps(t)
	// Both beats pin a mark: the first before the response is in.
	steps[0].BeatFX = []BeatFX{{Pin: 2}, {Pin: 1}}
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1, HoldMS: 1000})
	if err != nil {
		t.Fatal(err)
	}
	waited := false
	for i := range s.steps {
		st := s.steps[i]
		for b := range st.Beats {
			need := st.markPanels(b)
			if need == 0 || st.Animate == AnimNone || (st.fx(b).Pin == 0 && !st.noted[b]) {
				continue // no ring
			}
			at := st.pulseAt[b]
			if at < st.beatAt[b] {
				t.Errorf("step %d beat %d: ring at %.0f before its beat at %.0f", i, b, at, st.beatAt[b])
			}
			if math.IsInf(at, 1) {
				continue // its marks never show in the beat: no ring
			}
			if st.marksAt(at)&need != need {
				t.Errorf("step %d beat %d: ring at %.0f with marks %08b, want %08b", i, b, at, st.marksAt(at), need)
			}
			if at > st.beatAt[b] {
				waited = true
			}
		}
	}
	if !waited {
		t.Log("no beat had to wait for its marks")
	}
}

// A typed step's focus, zoom and ring wait for the marks: while the
// commands are still being typed there is nothing to point at, so no
// effect opens on the place a mark will be.
func TestFXWaitsForMarks(t *testing.T) {
	steps := storySteps(t)
	steps[2].BeatFX = []BeatFX{{Focus: true, Zoom: true}}
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1, HoldMS: 1200, LastHoldMS: 1200})
	if err != nil {
		t.Fatal(err)
	}
	st := s.steps[2]
	up := st.pulseAt[0]
	if math.IsInf(up, 0) || up <= st.beatAt[0] {
		t.Fatalf("marks up at %v, beat at %v: the fixture's marks must come after the beat starts", up, st.beatAt[0])
	}
	for tm := st.beatAt[0]; tm < up; tm += s.tick {
		if f := s.fxAt(st, 0, tm); f.beat >= 0 || f.spotK != 0 || f.zoomK != 0 {
			t.Fatalf("t=%v, marks up at %v: effects %+v before the marks", tm, up, f)
		}
	}
	seen := false
	for tm := up; tm < st.dur; tm += s.tick {
		if f := s.fxAt(st, 0, tm); int(f.spotK) == s.spotSteps() {
			seen = true
		}
	}
	if !seen {
		t.Error("the focus never plays once the marks are up")
	}
}

// A step much smaller than the area is framed closer while it plays, and
// its key frame is still the render at its own size: the evidence is never
// the scaled picture.
func TestSmallStepIsFramedAndKeyStaysTrue(t *testing.T) {
	steps := storySteps(t)[2:] // the terminal
	big := image.NewNRGBA(image.Rect(0, 0, steps[0].Final.Rect.Dx()*2, steps[0].Final.Rect.Dy()*3))
	fillRect(big, big.Rect, DefaultTheme.UI.ChromeBg)
	steps = append([]StoryStep{{Label: "Big", Final: big}}, steps...)
	cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 4, HoldMS: 200, LastHoldMS: 200, Keyframes: true}
	s, err := newStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	st := s.steps[1]
	if st.fit.z < fitMin || st.fit.z > fitMax {
		t.Fatalf("the small step's framing is %+v, want a zoom of %v to %v", st.fit, fitMin, fitMax)
	}
	if s.steps[0].fit.z > 1 {
		t.Errorf("the step that fills the area is framed: %+v", s.steps[0].fit)
	}
	// The framing keeps the whole step in view.
	r := st.Final.Rect.Add(st.off())
	v := st.fit
	if got := v.rect(r); got.Min.X < 0 || got.Min.Y < 0 || got.Max.X > s.lay.Width || got.Max.Y > s.lay.ContentH {
		t.Errorf("the framing cuts the step: %v in %dx%d", got, s.lay.Width, s.lay.ContentH)
	}
	scaledFrames := 0
	cfg.observe = func(fr *image.NRGBA, mask *image.Alpha, info frameInfo) {
		if info.step == 1 && !info.transition && mask.AlphaAt(5, flowBandH+5).A != 0 {
			scaledFrames++
		}
	}
	g, err := RenderStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if scaledFrames == 0 {
		t.Error("no frame of the small step was played in its framing")
	}
	k := g.Keyframes[len(g.Keyframes)-1]
	if k.Step != 1 {
		t.Fatalf("last key frame is of step %d", k.Step)
	}
	mask := image.NewAlpha(k.Image.Rect)
	area := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, s.lay.ContentH))
	s.composeStill(area, st, s.settled(st), mask)
	for y := 0; y < st.Final.Rect.Dy(); y++ {
		for x := 0; x < st.Final.Rect.Dx(); x++ {
			if mask.AlphaAt(x+st.ox, y+st.oy+flowBandH).A != 0 {
				continue
			}
			if got, want := k.Image.NRGBAAt(x+st.ox, y+st.oy+flowBandH), st.Final.NRGBAAt(x, y); got != want {
				t.Fatalf("key frame pixel %d,%d = %v, Final %v: the key frame is scaled", x, y, got, want)
			}
		}
	}
}
