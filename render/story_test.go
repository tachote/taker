package render

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tachote/taker/highlight"
)

const termSecret = "sk_live_ABCDEFGH12345678"

// termVariants renders a transcript whose command carries a secret that a
// pattern redacts — but only whole: its first half does not match.
func termVariants(t *testing.T) ([3]*image.NRGBA, *Geometry, map[int]bool) {
	t.Helper()
	src := "$ curl -s -H 'Authorization: Bearer " + termSecret + "' https://api.example.test/users\n" +
		"[{\"id\":1,\"name\":\"admin\",\"role\":\"admin\"}]\n" +
		"$ echo done\n" +
		"done\n"
	lines, err := highlight.TokenizeTabs(src, "text", "session.txt", DefaultTheme.Chroma, 8)
	if err != nil {
		t.Fatal(err)
	}
	at := strings.Index(src, termSecret) // the secret is on line 1
	var out [3]*image.NRGBA
	geo := &Geometry{}
	for v := VariantFinal; v <= VariantBlank; v++ {
		cfg := &Config{
			Lines: lines, Title: "session", Theme: DefaultTheme, noWarn: true, Terminal: true,
			Wrap: true, WrapWidth: 60,
			HighlightLines: highlight.Marks{2: {{Start: 25, End: 39}}},
			RedactRegions:  highlight.Marks{1: {{Start: at, End: at + len(termSecret)}}},
			RedactAsked:    true, WindowChrome: true, Variant: v,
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
	return out, geo, map[int]bool{1: true, 3: true}
}

func storySteps(t *testing.T) []StoryStep {
	h, hg := httpVariants(t)
	s, sg := snapVariants(t)
	tm, tg, typed := termVariants(t)
	return []StoryStep{
		{Label: "Request", Theme: BurpTheme, Final: h[0], NoMarks: h[1], Blank: h[2], Geo: hg, Animate: AnimSend,
			Beats:  []string{"The attacker logs in with a password of \uE000.", "The server answers with an admin token."},
			Status: "200 OK", ElapsedMS: 143, Lang: "en"},
		{Label: "Code", Final: s[0], NoMarks: s[1], Blank: s[2], Geo: sg, Animate: AnimReveal,
			Beats: []string{"The query is built by concatenating user input."}},
		{Label: "Effect", Final: tm[0], NoMarks: tm[1], Blank: tm[2], Geo: tg, Animate: AnimType, TypeLines: typed,
			Beats: []string{"With the token the attacker lists every user."}},
	}
}

// Every pixel of every frame's evidence area is a pixel of one of the
// step's renders at the same place, or was drawn by an overlay; nothing in
// the redacted span ever shows anything but the box or the empty row.
func TestStoryFramesComeFromRenders(t *testing.T) {
	steps := storySteps(t)
	// Badges, a callout, a spotlight and a zoom: chrome, or scaled pixels
	// the mask covers, never a new rendering.
	for i, fx := range map[int][]BeatFX{0: {{}, {Pin: 1, Callout: true}}, 2: {{Focus: true, Zoom: true}}} {
		if len(steps[i].Geo.Marks) == 0 {
			t.Fatalf("step %d has no marks to point at", i)
		}
		steps[i].BeatFX = fx
	}
	// The HTTP panes in an inset card: its corners and shadow are chrome.
	steps[0].Card = true
	// Evened, as a flow plays them: the padding rows are the render's too.
	EvenHeights(steps)
	frames, overlays, cardFrames := 0, 0, 0
	seen := map[int]bool{}
	cards := []CardStage{{Label: "Request", Impact: "write:admin"}, {Label: "Code"}, {Label: "Effect", Impact: "admins listed"}}
	cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Transition: TransitionFade, Speed: 4, HoldMS: 300, LastHoldMS: 300,
		Intro: &StoryCard{Title: "Token", Summary: "A summary.", Stages: cards}, Outro: &StoryCard{Stages: cards, Verdict: "Admin"}}
	lay := StoryLayout{}
	cfg.observe = func(fr *image.NRGBA, mask *image.Alpha, info frameInfo) {
		if info.step < 0 {
			cardFrames++ // a card: the spec's words on chrome, no evidence
		}
		if info.transition {
			return
		}
		frames++
		st := steps[info.step]
		ox, oy := (fr.Rect.Dx()-st.Final.Rect.Dx())/2, 0
		if st.Card {
			oy = cardMargin
			if spare := lay.ContentH - st.Final.Rect.Dy() - 2*cardMargin; spare > 0 {
				oy += int(float64(spare) * shortStepRise)
			}
		} else if spare := lay.ContentH - st.Final.Rect.Dy(); spare > 0 {
			oy = int(float64(spare) * shortStepRise)
		}
		for y := flowBandH; y < flowBandH+lay.ContentH; y++ {
			for x := 0; x < fr.Rect.Dx(); x++ {
				if mask.AlphaAt(x, y).A != 0 {
					overlays++
					continue
				}
				got := fr.NRGBAAt(x, y)
				p := image.Pt(x-ox, y-flowBandH-oy)
				if !p.In(st.Final.Rect) {
					if got != DefaultTheme.UI.ChromeBg {
						t.Fatalf("step %d: pixel (%d,%d) outside the step is %v", info.step, x, y, got)
					}
					continue
				}
				f, n, b := st.Final.NRGBAAt(p.X, p.Y), st.NoMarks.NRGBAAt(p.X, p.Y), st.Blank.NRGBAAt(p.X, p.Y)
				if got != f && got != n && got != b {
					t.Fatalf("step %d: pixel (%d,%d) = %v is in no render (final %v, no marks %v, blank %v)",
						info.step, x, y, got, f, n, b)
				}
			}
		}
		seen[info.step] = true
	}
	var err error
	if lay, err = LayoutStory(steps); err != nil {
		t.Fatal(err)
	}
	// The GIF, and the video, which samples every frame.
	for _, video := range []bool{false, true} {
		frames, overlays, cardFrames = 0, 0, 0
		clear(seen)
		if video {
			_, err = RenderStoryVideo(cfg, func(int, int, float64) (io.Writer, error) { return nil, nil })
		} else {
			_, err = RenderStory(cfg)
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(seen) != len(steps) || frames < 20 || overlays == 0 || cardFrames < 4 {
			t.Fatalf("video %v: checked %d frames over steps %v, %d overlay pixels, %d card frames", video, frames, seen, overlays, cardFrames)
		}
	}
}

// A partial render of the typed command would put the secret's first half
// on screen: the pattern only matches it whole. The story never renders a
// partial line, so while the command is typed the secret's cells show the
// empty row or the box, never ink.
func TestStoryTypingNeverShowsAPartialSecret(t *testing.T) {
	re := regexp.MustCompile(`sk_live_[A-Za-z0-9]{16,}`)
	if re.MatchString(termSecret[:16]) {
		t.Fatal("the test needs a prefix the pattern does not match")
	}
	imgs, geo, typed := termVariants(t)
	// The redaction box: where Final differs from Blank but agrees with
	// NoMarks on line 1, past the secret's start cell.
	var row RowGeom
	for _, r := range geo.Rows {
		if r.Line == 1 && !r.Continuation {
			row = r
			break
		}
	}
	src := "$ curl -s -H 'Authorization: Bearer "
	at := len([]rune(src))
	if row.Cells() <= at {
		t.Fatalf("row 1 has %d cells", row.Cells())
	}
	box := image.Rect(row.Stops[at-1], row.Rect.Min.Y, row.Rect.Max.X, row.Rect.Max.Y)
	st := StoryStep{Label: "x", Final: imgs[0], NoMarks: imgs[1], Blank: imgs[2], Geo: geo, Animate: AnimType, TypeLines: typed}
	partial := 0
	cfg := &StoryConfig{Steps: []StoryStep{st}, Theme: DefaultTheme, HoldMS: 100, LastHoldMS: 100}
	cfg.observe = func(fr *image.NRGBA, mask *image.Alpha, info frameInfo) {
		ox := (fr.Rect.Dx() - imgs[0].Rect.Dx()) / 2
		inked := false
		for y := box.Min.Y; y < box.Max.Y; y++ {
			for x := box.Min.X; x < box.Max.X; x++ {
				fx, fy := x+ox, y+flowBandH
				if mask.AlphaAt(fx, fy).A != 0 {
					continue
				}
				got := fr.NRGBAAt(fx, fy)
				if got != imgs[0].NRGBAAt(x, y) && got != imgs[2].NRGBAAt(x, y) {
					t.Fatalf("pixel (%d,%d) of the redacted span shows %v", x, y, got)
				}
				if got != imgs[2].NRGBAAt(x, y) {
					inked = true
				}
			}
		}
		if inked {
			partial++
		}
	}
	if _, err := RenderStory(cfg); err != nil {
		t.Fatal(err)
	}
	if partial == 0 {
		t.Fatal("the box never showed")
	}
}

// Narration wraps inside the band and refuses nothing it can fit; a
// redaction box counts as a fixed number of cells.
func TestWrapNarration(t *testing.T) {
	got := wrapNarration("one two three four five", 9)
	want := []string{"one two", "three", "four five"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("wrap = %q, want %q", got, want)
	}
	if got := wrapNarration("ab \uE000 cd", 8); len(got) != 3 {
		t.Errorf("a box of %d cells should push cd down: %q", narrBoxRune, got)
	}
	if got := wrapNarration("abcdefghijkl", 5); fmt.Sprint(got) != "[abcde fghij kl]" {
		t.Errorf("long word = %q", got)
	}
	if got := wrapNarration("a\nb", 20); len(got) != 2 {
		t.Errorf("newline = %q", got)
	}
}

// A beat lasts as long as it takes to type and read; a step lasts at least
// as long as its beats; speed shortens everything.
func TestStoryTiming(t *testing.T) {
	steps := storySteps(t)
	g1, err := RenderStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1, HoldMS: 1000, LastHoldMS: 2000})
	if err != nil {
		t.Fatal(err)
	}
	g2, err := RenderStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 2, HoldMS: 1000, LastHoldMS: 2000})
	if err != nil {
		t.Fatal(err)
	}
	for i, st := range g1.Steps {
		need := 0.0
		for _, b := range steps[i].Beats {
			need += beatMS(b, 1)
		}
		if d := float64(st.EndMS - st.StartMS); d < need {
			t.Errorf("step %d lasts %.0fms, its beats need %.0fms", i, d, need)
		}
		if st.Phases[0].Beat != 0 {
			t.Errorf("step %d: the first beat does not start with the first phase", i)
		}
	}
	if steps[0].Animate == AnimSend {
		names := []string{}
		for _, p := range g1.Steps[0].Phases {
			names = append(names, p.Name)
		}
		if got := strings.Join(names, ","); got != "request,send,response,hold" && got != "request,marks,send,response,marks,hold" && got != "request,send,response,marks,hold" {
			t.Errorf("send phases = %v", names)
		}
		// The second beat comes in with the response.
		for _, p := range g1.Steps[0].Phases {
			if p.Name == "response" && p.Beat != 1 {
				t.Errorf("beat 2 is not at the response")
			}
		}
	}
	d1, d2 := g1.Steps[2].EndMS, g2.Steps[2].EndMS
	if !(d2 < d1*6/10) {
		t.Errorf("speed 2 ends at %dms, speed 1 at %dms", d2, d1)
	}
	if testing.Verbose() {
		for i, st := range g1.Steps {
			for _, p := range st.Phases {
				t.Logf("step %d %-9s %6d–%6d beat %d", i, p.Name, p.StartMS, p.EndMS, p.Beat)
			}
		}
		t.Logf("%d bytes", len(g1.Data))
	}
}

// TAKER_STORY_DUMP=dir writes the story and every distinct frame, for a
// person to look at.
func TestStoryDump(t *testing.T) {
	dir := os.Getenv("TAKER_STORY_DUMP")
	if dir == "" {
		t.Skip("set TAKER_STORY_DUMP")
	}
	for _, th := range []*Theme{DefaultTheme, mustTheme(t, "github-light")} {
		steps := storySteps(t)
		n := 0
		cfg := &StoryConfig{Steps: steps, Theme: th, Title: "IDOR · admin", Transition: TransitionFade, Speed: 1, HoldMS: 1200, LastHoldMS: 2500}
		sub := filepath.Join(dir, th.Name)
		_ = os.MkdirAll(sub, 0o755)
		cfg.observe = func(fr *image.NRGBA, _ *image.Alpha, info frameInfo) {
			n++
			var b bytes.Buffer
			_ = png.Encode(&b, fr)
			_ = os.WriteFile(filepath.Join(sub, fmt.Sprintf("f%04d-s%d.png", n, info.step)), b.Bytes(), 0o644)
		}
		g, err := RenderStory(cfg)
		if err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, th.Name+".gif"), g.Data, 0o644)
		dec, err := gif.DecodeAll(bytes.NewReader(g.Data))
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d frames observed, %d in gif, %d bytes", th.Name, n, len(dec.Image), len(g.Data))
	}
}

func mustTheme(t *testing.T, name string) *Theme {
	th, ok := Themes[name]
	if !ok {
		t.Fatalf("no theme %s", name)
	}
	return th
}

func phaseNames(st StepTiming) string {
	var names []string
	for _, p := range st.Phases {
		names = append(names, fmt.Sprintf("%s/%d", p.Name, p.Beat))
	}
	return strings.Join(names, ",")
}

// A beat tied to a moment starts there; the others keep their order; a
// command is a moment of its own; a moment the step lacks is an error.
func TestStoryBeatAt(t *testing.T) {
	steps := storySteps(t)
	steps[0].Beats = []string{"One.", "Two.", "Three."}
	steps[0].BeatAt = []string{"send", "", "hold"}
	steps[2].Beats = []string{"First command.", "Second command."}
	steps[2].BeatAt = []string{"", "cmd:2"}
	g, err := RenderStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1, HoldMS: 1000, LastHoldMS: 2000})
	if err != nil {
		t.Fatal(err)
	}
	got := phaseNames(g.Steps[0])
	if !strings.Contains(got, "request/1") || !strings.Contains(got, "send/0") || !strings.HasSuffix(got, "hold/2") {
		t.Errorf("http phases = %s", got)
	}
	if got := phaseNames(g.Steps[2]); !strings.HasPrefix(got, "cmd:1/0,cmd:2/1") {
		t.Errorf("term phases = %s", got)
	}
	for _, at := range []string{"cmd:3", "request"} {
		steps := storySteps(t)
		steps[2].BeatAt = []string{at}
		_, err := RenderStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1})
		var be *BeatError
		if !errors.As(err, &be) || be.Step != 2 || be.Beat != 0 || !strings.Contains(err.Error(), "cmd:1, cmd:2") {
			t.Errorf("at %q: err = %v", at, err)
		}
	}
}

// A step with two labels takes two circles of the band, and the band moves
// to the second as the request crosses; the next step starts after both.
func TestStoryStages(t *testing.T) {
	steps := storySteps(t)
	steps[0].Labels = []string{"Request", "Response"}
	var bandK []int16
	cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1, HoldMS: 300, LastHoldMS: 300}
	s, err := newStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(s.stage) != "[0 2 3]" {
		t.Fatalf("stages = %v", s.stage)
	}
	for _, ph := range s.steps[0].phases {
		bandK = append(bandK, ph.motion(ph.anim).bandK)
	}
	if bandK[0] != 0 || bandK[len(bandK)-1] != arrowSteps {
		t.Errorf("band progress by phase = %v", bandK)
	}
	// One clock: a phase's stage is its band's; the send keeps the band
	// short of half way, so the first stage lasts until the response.
	st0 := s.steps[0]
	for _, ph := range st0.phases {
		for _, ms := range []float64{0, ph.anim / 2, ph.anim} {
			k := ph.motion(ms).bandK
			if ph.name == "send" && st0.bandStage(k) != 0 {
				t.Errorf("the band reaches the response's stage during the send (%d)", k)
			}
		}
		if ph.name == "response" && st0.phaseStage(ph) != 1 {
			t.Errorf("the response does not open the second stage")
		}
	}
	if st0.bandStage(arrowSteps) != 1 || st0.bandStage(0) != 0 || st0.bandStage(arrowSteps/2) != 1 || st0.bandStage(arrowSteps/2-1) != 0 {
		t.Errorf("bandStage does not turn at half way")
	}
	if st0.shownBeat(0, 1) != -1 || st0.shownBeat(0, 0) != 0 {
		t.Errorf("the request's beat shows under the response's chip")
	}
	steps[1].Labels = []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	if _, err := RenderStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1}); err == nil {
		t.Errorf("too many stages: no error")
	}
}

// A response shown alone has a pane for the status chip; a request alone
// does not.
func TestStoryStatusChipAlone(t *testing.T) {
	steps := storySteps(t)
	ss := &storyStep{StoryStep: steps[0]}
	ss.Geo = &Geometry{Panels: ss.Geo.Panels[1:]}
	if ss.responsePanel() != 0 {
		t.Fatalf("response panel = %d", ss.responsePanel())
	}
	ss.Geo.Panels = []PanelGeom{{Name: "Request", TitleBand: image.Rect(0, 0, 9, 9)}}
	if ss.responsePanel() != -1 {
		t.Errorf("a request alone has a chip")
	}
}

// The sending chip counts the round trip up at a fixed width, then the
// status chip takes over; the band declares the redactions.
func TestSendChipAndRedactLabel(t *testing.T) {
	st := &storyStep{StoryStep: StoryStep{Lang: "es", ElapsedMS: 143, Status: "200 OK"}}
	if got := chipText(st, true, 7); got != "Enviando…   7 ms" {
		t.Errorf("sending chip = %q", got)
	}
	if a, b := chipText(st, true, 7), chipText(st, true, 143); utf8.RuneCountInString(a) != utf8.RuneCountInString(b) {
		t.Errorf("the chip changes width: %q vs %q", a, b)
	}
	if got := chipText(st, false, 0); got != "200 OK · 143 ms" {
		t.Errorf("status chip = %q", got)
	}
	st.ElapsedMS = -1
	if got := chipText(st, true, -1); got != "Enviando…" {
		t.Errorf("sending chip without elapsed_ms = %q", got)
	}
	for _, tc := range []struct {
		lang  string
		n     int
		asked bool
		want  string
	}{
		{"es", 3, true, "3 regiones redactadas"}, {"es", 1, true, "1 región redactada"},
		{"en", 0, true, "0 regions redacted"}, {"en", 0, false, ""}, {"en", 2, false, "2 regions redacted"},
	} {
		if got := redactLabel(tc.lang, tc.n, tc.asked); got != tc.want {
			t.Errorf("redactLabel(%s, %d, %v) = %q, want %q", tc.lang, tc.n, tc.asked, got, tc.want)
		}
	}
	// Without a measured time the chip invents none: no count while
	// sending, the bare status once it lands.
	un := &storyStep{StoryStep: StoryStep{Lang: "en", ElapsedMS: -1, Status: "200 OK"}}
	for _, ms := range []int32{0, 7, 500} {
		if got := chipText(un, true, ms); got != "Sending…" {
			t.Errorf("unmeasured sending chip at %d ms = %q", ms, got)
		}
	}
	if got := chipText(un, false, 500); got != "200 OK" {
		t.Errorf("unmeasured status chip = %q", got)
	}
}

func TestStageChipDropsDefaultLabel(t *testing.T) {
	cases := []struct {
		lang, label, want string
		n                 int
	}{
		{"en", "Step 1", "Step 1", 1},
		{"es", "Step 2", "Paso 2", 2},
		{"es", "", "Paso 3", 3},
		{"es", "Respuesta", "Paso 2 · Respuesta", 2},
		{"en", "Step 1", "Step 2 · Step 1", 2},
	}
	for _, c := range cases {
		if got := stageChip(c.lang, c.n, c.label); got != c.want {
			t.Errorf("stageChip(%q, %d, %q) = %q, want %q", c.lang, c.n, c.label, got, c.want)
		}
	}
}

// A beat is typed, then held for what is left of its reading time: the
// reading overlaps the typing, and the hold is never under 1.2 s. The intro
// card stays 1.8 to 2.5 s by its words; the outro holds 3 s once its
// verdict has landed.
func TestStoryPacing(t *testing.T) {
	short := "Two words."
	typ := float64(utf8.RuneCountInString(short)) * 1000 / narrCPS
	if got, want := beatMS(short, 1), typ+1200; math.Abs(got-want) > 1e-6 {
		t.Errorf("short beat = %.0f ms, want %.0f (typed, then the 1.2 s floor)", got, want)
	}
	long := strings.Repeat("palabra ", 30)
	typ = float64(utf8.RuneCountInString(long)) * 1000 / narrCPS
	if got, want := beatMS(long, 1), typ+290*30-0.6*typ; math.Abs(got-want) > 1e-6 {
		t.Errorf("long beat = %.0f ms, want %.0f", got, want)
	}
	if got := beatMS(long, 2); math.Abs(got-beatMS(long, 1)/2) > 1e-6 {
		t.Errorf("speed 2 does not halve the beat: %.0f", got)
	}
	steps := storySteps(t)
	cards := []CardStage{{Label: "Request", Impact: "write:admin"}, {Label: "Code"}, {Label: "Effect"}}
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1,
		Intro: &StoryCard{Title: "T", Stages: cards}, Outro: &StoryCard{Stages: cards, Verdict: "V"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		card StoryCard
		want float64
	}{
		{StoryCard{Title: "Token"}, 1500},
		{StoryCard{Title: "A title", Summary: "eleven more words in a summary of it, then four more"}, 700 + 110*13},
		{StoryCard{Title: strings.Repeat("w ", 40)}, 2500},
	} {
		if got := s.cardMS(&c.card, false); got != c.want {
			t.Errorf("intro %q stays %.0f ms, want %.0f", c.card.Title+" "+c.card.Summary, got, c.want)
		}
	}
	long3 := []CardStage{{Impact: strings.Repeat("x", 200)}, {Impact: strings.Repeat("y", 200)}}
	if got := s.cardMS(&StoryCard{Stages: long3, Verdict: "V"}, true); got > 5000 {
		t.Errorf("outro stays %.0f ms, past 5 s", got)
	}
	for _, c := range []*StoryCard{{Stages: cards, Verdict: "V"}, {Stages: cards}} {
		if got, want := s.cardMS(c, true), s.cardLandedMS(c)+3000; got != want {
			t.Errorf("outro (verdict %q) stays %.0f ms, want %.0f: 3 s after it lands", c.Verdict, got, want)
		}
	}
	// The intro's chips come in 150 ms apart, after its text, and the card
	// is still for its last 800 ms at least.
	intro := &StoryCard{Title: "T", Summary: "S", Stages: cards}
	if d := s.introChipMS(intro, 1) - s.introChipMS(intro, 0); d != 150 {
		t.Errorf("chips %.0f ms apart, want 150", d)
	}
	if s.cardMS(intro, false)-s.cardSettleMS(intro, false) < 800 {
		t.Error("the intro has no still look before it goes")
	}
	// The verdict pulses once: a frame at its pulse differs from the
	// settled card, which a frame long after equals.
	outro := &StoryCard{Stages: cards[1:], Verdict: "Admin", Lang: "en"}
	in := s.verdictInMS(outro)
	settled := s.cardFrame(outro, true, 1e6)
	if !bytes.Equal(s.cardFrame(outro, true, in+cardFadeMS+50).Pix, settled.Pix) {
		t.Error("the card moves before the pulse")
	}
	if bytes.Equal(s.cardFrame(outro, true, in+cardPulseAtMS+rippleMS/3).Pix, settled.Pix) {
		t.Error("the verdict does not pulse")
	}
}

// Marks are lettered across the flow; a whole-line highlight takes no
// letter, no badge and no pin, and the caption names what a beat cites.
func TestMarkLetters(t *testing.T) {
	steps := storySteps(t)
	geo := *steps[0].Geo
	r := geo.Rows[0].Rect
	geo.Marks = append([]MarkGeom{{Rect: image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Max.Y), Line: true}}, geo.Marks...)
	steps[0].Geo = &geo
	steps[0].BeatFX = []BeatFX{{}, {Pin: 1, Callout: true}}
	steps[2].BeatFX = []BeatFX{{Focus: true}}
	s, err := newStory(&StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	a, c := s.steps[0], s.steps[2]
	if len(a.pins) != len(geo.Marks)-1 || a.pins[0] != 1 || len(a.badges) != len(a.pins) {
		t.Fatalf("step 1 pins %v, badges %d, of %d marks: the whole-line one must take none", a.pins, len(a.badges), len(geo.Marks))
	}
	if want := len(a.pins) + len(s.steps[1].pins); c.letter0 != want {
		t.Errorf("step 3 letters start at %d, want %d", c.letter0, want)
	}
	if got := a.cites(1); len(got) != 1 || got[0] != "A" {
		t.Errorf("pin 1 cites %v, want [A]", got)
	}
	if got := a.cites(0); got != nil {
		t.Errorf("a plain beat cites %v", got)
	}
	if got, want := a.region(1), geo.Marks[1].Rect; got != want {
		t.Errorf("pin 1 points at %v, want the first real mark %v", got, want)
	}
	if got := c.cites(0); len(got) != len(c.pins) || got[0] != MarkLetter(c.letter0) {
		t.Errorf("a focus beat cites %v, want every mark of its step from %s", got, MarkLetter(c.letter0))
	}
	for _, tc := range []struct {
		lang    string
		letters []string
		want    string
	}{
		{"es", []string{"A"}, "(marca A)"},
		{"es", []string{"B", "C"}, "(marcas B y C)"},
		{"en", []string{"A", "B", "C"}, "(marks A, B and C)"},
		{"en", nil, ""},
	} {
		if got := CiteMarks(tc.lang, tc.letters); got != tc.want {
			t.Errorf("CiteMarks(%s, %v) = %q, want %q", tc.lang, tc.letters, got, tc.want)
		}
	}
	for i, l := range []string{"A", "Z", "AA", "AZ", "BA"} {
		n := []int{0, 25, 26, 51, 52}[i]
		if MarkLetter(n) != l || MarkIndex(l) != n {
			t.Errorf("letter %d: %q / %d, want %q", n, MarkLetter(n), MarkIndex(l), l)
		}
	}
	if MarkIndex("a") != -1 || MarkIndex("") != -1 || MarkIndex("A1") != -1 {
		t.Error("MarkIndex takes only capital letters")
	}
}

// A mark's text is what it covers as drawn: a run under a box is one
// RedactRune, a wrapped line joins without a space.
func TestMarkText(t *testing.T) {
	row := func(y, line int, text string, cont bool) RowGeom {
		r := RowGeom{Rect: image.Rect(0, y, 200, y+10), TextX: 0, Text: text, Line: line, Continuation: cont}
		for i := range text {
			r.Stops = append(r.Stops, (i+1)*10)
		}
		return r
	}
	g := &Geometry{
		Rows:       []RowGeom{row(0, 3, "key=sk_abc", false), row(10, 3, "def;", true), row(20, 4, "other", false)},
		Marks:      []MarkGeom{{Rect: image.Rect(0, 0, 200, 20)}},
		Redactions: []image.Rectangle{image.Rect(40, 0, 100, 10), image.Rect(0, 10, 30, 20)},
	}
	text, line := g.MarkText(0)
	if want := "key=;"; text != want || line != 3 {
		t.Errorf("MarkText = %q line %d, want %q line 3", text, line, want)
	}
}

// The stepper, the narration chip and the status chip keep one clock: in
// every frame of a step the band's brighter circle is the stage the chip
// names, the card shows only a beat of that stage, and a split send step
// turns to its response's stage in the very frame the status chip shows
// the status.
func TestStepperFollowsNarration(t *testing.T) {
	steps := storySteps(t)
	steps[0].Labels = []string{"Request", "Response"}
	for _, speed := range []float64{1, 2.5} {
		cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: speed, HoldMS: 300, LastHoldMS: 300, FPS: 30}
		s, err := newStory(cfg)
		if err != nil {
			t.Fatal(err)
		}
		frames, turned := 0, 0
		prevChip, prevStep := -1, -1
		cfg.observe = func(_ *image.NRGBA, _ *image.Alpha, fi frameInfo) {
			if fi.step < 0 || fi.transition {
				prevChip = -1
				return
			}
			if fi.step != prevStep {
				prevChip, prevStep = -1, fi.step
			}
			frames++
			st := s.steps[fi.step]
			if got := int(math.Round(fi.band)); got != fi.chip {
				t.Errorf("speed %g step %d: band at %.3f (stage %d), narration chip names stage %d", speed, fi.step, fi.band, got, fi.chip)
			}
			if fi.text >= 0 && s.stage[fi.step]+st.beatStage[fi.text] != fi.chip {
				t.Errorf("speed %g step %d: beat %d of stage %d under the chip of stage %d", speed, fi.step, fi.text, s.stage[fi.step]+st.beatStage[fi.text], fi.chip)
			}
			if st.split && st.Animate == AnimSend && (fi.chip == s.stage[fi.step]+1) != fi.status {
				t.Errorf("speed %g step %d: chip stage %d with the status shown %v", speed, fi.step, fi.chip, fi.status)
			}
			if prevChip >= 0 && fi.chip != prevChip {
				turned++
			}
			prevChip = fi.chip
		}
		s.run(gifSink{newFrameSink(s.lay.Width, s.lay.Height)})
		if frames == 0 || turned != 1 {
			t.Errorf("speed %g: %d frames, the stage turned %d times inside a step, want once", speed, frames, turned)
		}
	}
}
