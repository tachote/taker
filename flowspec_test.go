package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/gif"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tachote/taker/render"
)

const (
	specSecret = "sk_live_4xT9mK2pQrN8vW1"
	specReq    = "POST /oauth2/token HTTP/1.1\nHost: auth.example.test\nContent-Type: application/x-www-form-urlencoded\n\ngrant_type=client_credentials&client_secret=" + specSecret + "\n"
	specRes    = "HTTP/1.1 200 OK\nContent-Type: application/json\n\n{\"access_token\": \"tok_A1B2C3D4E5F6G7H8\", \"scope\": \"write:admin\"}\n"
	specTerm   = "$ curl -s https://api.example.test/admin/users -H 'Authorization: Bearer tok_A1B2C3D4E5F6G7H8'\n[{\"id\": 1, \"role\": \"admin\"}]\n"
	specCode   = "def token():\n    scope = request.form[\"scope\"]\n    return issue(scope)\n"
)

// specDir writes the fixtures a spec names and returns the directory.
func specDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"req.http": specReq, "res.http": specRes, "session.txt": specTerm, "token.py": specCode,
	})
	return dir
}

func writeSpec(t *testing.T, dir, name string, spec any) {
	t.Helper()
	var data []byte
	switch s := spec.(type) {
	case string:
		data = []byte(s)
	default:
		var err error
		if data, err = json.MarshalIndent(s, "", "  "); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

type obj = map[string]any

func goodSpec() obj {
	return obj{
		"title":     "Token → admin",
		"lang":      "es",
		"redact":    []any{specSecret},
		"redact_re": []any{`tok_[A-Z0-9]{16}`},
		"steps": []any{
			obj{"label": "Request", "kind": "http", "request": "req.http", "response": "res.http",
				"mark": `"scope": "write:admin"`, "elapsed_ms": 143,
				"say": []any{"The client sends its secret " + specSecret + ".", "The server answers with write:admin."}},
			obj{"label": "Code", "kind": "snap", "file": "token.py", "hl": "2", "say": "The scope is copied as asked."},
			obj{"label": "Effect", "kind": "term", "file": "session.txt", "mark": `"role": "admin"`,
				"say": "With tok_A1B2C3D4E5F6G7H8 anyone lists the admins."},
		},
	}
}

// A spec that cannot be used is refused before anything renders, with the
// JSON path of what is wrong and the exit code of its class.
func TestFlowSpecRefusals(t *testing.T) {
	dir := specDir(t)
	step := func(kv obj) obj {
		s := goodSpec()
		s["steps"] = []any{kv}
		return s
	}
	long := strings.Repeat("A beat that goes on and on about the request. ", 12)
	for _, tc := range []struct {
		name string
		spec any
		code int
		want string
	}{
		{"typo in a key", step(obj{"kind": "http", "request": "req.http", "reponse": "res.http"}), exitUsage,
			`steps[0].reponse: unknown key (did you mean "response"?)`},
		{"unknown top key", obj{"steps": []any{obj{"kind": "term", "file": "session.txt"}}, "colour": "x"}, exitUsage,
			`colour: unknown key`},
		{"bad kind", step(obj{"kind": "video", "file": "a.mp4"}), exitUsage, `steps[0].kind: must be http, term, snap or image, got "video"`},
		{"exec key", step(obj{"kind": "term", "file": "session.txt", "exec": "id"}), exitUsage, "steps[0].exec: a flow spec never runs commands"},
		{"exec kind", step(obj{"kind": "exec", "command": "id"}), exitUsage, "never runs commands"},
		{"missing file", step(obj{"kind": "http", "request": "nope.http"}), exitInput, "steps[0].request: stat "},
		{"key of another kind", step(obj{"kind": "term", "file": "session.txt", "hr": "1"}), exitUsage, "steps[0].hr: unknown key"},
		{"wrong type", step(obj{"kind": "snap", "file": "token.py", "context": "3"}), exitUsage, "steps[0].context: must be a whole number, got a string"},
		{"empty mark", step(obj{"kind": "snap", "file": "token.py", "mark": []any{""}}), exitUsage, "steps[0].mark[0]: is empty"},
		{"send with one pane", step(obj{"kind": "http", "request": "req.http", "animate": "send"}), exitUsage, `steps[0].animate: "send" needs a request and a response`},
		{"animation of another kind", step(obj{"kind": "snap", "file": "token.py", "animate": "type"}), exitUsage, `steps[0].animate: a snap step plays auto, reveal, none`},
		{"redaction on an image", step(obj{"kind": "image", "file": "x.png", "redact": "zz-needle-zz"}), exitUsage, "steps[0].redact: an image step shows the PNG as it is"},
		{"beat too long", step(obj{"kind": "term", "file": "session.txt", "say": long}), exitUsage, "steps[0].say: wraps to"},
		{"no steps", obj{"steps": []any{}}, exitUsage, "steps: a flow takes 1 to 8 steps, got 0"},
		{"bad lang", obj{"lang": "fr", "steps": []any{obj{"kind": "term", "file": "session.txt"}}}, exitUsage, `lang: must be "en" or "es"`},
		{"bad json", "{\n  \"steps\": [\n    {\"kind\": \"term\",}\n  ]\n}", exitUsage, "spec: invalid JSON at line 3"},
		{"kind left out", step(obj{"file": "session.txt"}), exitUsage, `steps[0]: give "kind"`},
		{"bad redact pattern", step(obj{"kind": "term", "file": "session.txt", "redact_re": "("}), exitUsage, "steps[0]: parse --redact-re"},
		{"title holds a needle", func() obj { s := goodSpec(); s["title"] = "Leak of " + specSecret; return s }(), exitUsage,
			"title: holds a value that redact or redact_re hides"},
		{"label holds a pattern match", step(obj{"label": "tok_A1B2C3D4E5F6G7H8", "kind": "term", "file": "session.txt"}), exitUsage,
			"steps[0].label: holds a value"},
		{"label splits a needle with a ZWSP", step(obj{"labels": []any{"Request", "sk_live_4xT9\u200bmK2pQrN8vW1"}, "kind": "http", "request": "req.http", "response": "res.http"}), exitUsage,
			"steps[0].labels[1]: holds a value"},
		{"two labels on one pane", step(obj{"labels": []any{"A", "B"}, "kind": "http", "request": "req.http"}), exitUsage,
			"steps[0].labels: two labels name a sent request and its response"},
		{"beat at a moment the step lacks", step(obj{"kind": "term", "file": "session.txt", "say": []any{obj{"text": "x", "at": "cmd:3"}}}), exitUsage,
			`steps[0].say[0].at: no moment "cmd:3" in this step (it has cmd:1, hold)`},
		{"beat at no moment", step(obj{"kind": "term", "file": "session.txt", "say": []any{obj{"text": "x", "at": "later"}}}), exitUsage,
			`steps[0].say[0].at: `},
		{"two beats at one moment", step(obj{"kind": "term", "file": "session.txt", "say": []any{obj{"text": "x", "at": "hold"}, obj{"text": "y", "at": "hold"}}}), exitUsage,
			`steps[0].say[1].at: say[0] already starts at this moment`},
		{"pin past the marks", step(obj{"kind": "term", "file": "session.txt", "mark": "role", "say": []any{obj{"text": "x", "pin": 2}}}), exitUsage,
			`steps[0].say[0].pin: the step has 1 mark(s) (A), got pin 2`},
		{"pin zero", step(obj{"kind": "term", "file": "session.txt", "mark": "admin", "say": []any{obj{"text": "x", "pin": 0}}}), exitUsage,
			`steps[0].say[0].pin: must be a mark's letter or its number in the step`},
		{"pin not a letter", step(obj{"kind": "term", "file": "session.txt", "mark": "admin", "say": []any{obj{"text": "x", "pin": "a"}}}), exitUsage,
			`steps[0].say[0].pin: must be a mark's letter (A, B, ...) or its number in the step, got "a"`},
		{"pin letter of another step", step(obj{"kind": "term", "file": "session.txt", "mark": "admin", "say": []any{obj{"text": "x", "pin": "Z"}}}), exitUsage,
			`steps[0].say[0].pin: mark Z is not in this step, whose marks are A`},
		{"pin on a whole-line highlight", step(obj{"kind": "http", "request": "req.http", "hr": "1", "say": []any{obj{"text": "x", "pin": 1}}}), exitUsage,
			`steps[0].say[0].pin: the step's highlights are whole lines, which take no pin`},
		{"callout without marks", step(obj{"kind": "term", "file": "session.txt", "say": []any{obj{"text": "x", "style": "callout"}}}), exitUsage,
			`steps[0].say[0]: the step has no marks to point at`},
		{"bad style", step(obj{"kind": "term", "file": "session.txt", "say": []any{obj{"text": "x", "style": "bubble"}}}), exitUsage,
			`steps[0].say[0].style: must be footer or callout`},
		{"zoom not a bool", step(obj{"kind": "term", "file": "session.txt", "say": []any{obj{"text": "x", "zoom": "yes"}}}), exitUsage,
			`steps[0].say[0].zoom: must be true or false`},
		{"unknown beat key", step(obj{"kind": "term", "file": "session.txt", "say": []any{obj{"text": "x", "spot": true}}}), exitUsage,
			`steps[0].say[0].spot: unknown key`},
		{"callout too long", step(obj{"kind": "term", "file": "session.txt", "mark": "admin", "say": []any{obj{"text": strings.Repeat("palabra ", 60), "style": "callout"}}}), exitUsage,
			`steps[0].say[0]: wraps to`},
		{"summary holds a needle", func() obj { s := goodSpec(); s["intro"] = obj{"summary": "Uses " + specSecret}; return s }(), exitUsage,
			"intro.summary: holds a value that redact or redact_re hides"},
		{"verdict holds a pattern match", func() obj { s := goodSpec(); s["outro"] = obj{"verdict": "tok_A1B2C3D4E5F6G7H8"}; return s }(), exitUsage,
			"outro.verdict: holds a value"},
		{"impact holds a needle", step(obj{"kind": "term", "file": "session.txt", "impact": "Leaks " + specSecret}), exitUsage,
			"steps[0].impact: holds a value"},
		{"impact per stage", step(obj{"kind": "term", "file": "session.txt", "impact": []any{"a", "b"}}), exitUsage,
			"steps[0].impact: takes one line per stage, 1 here, got 2"},
		{"intro without a title", obj{"intro": true, "steps": []any{obj{"kind": "term", "file": "session.txt"}}}, exitUsage,
			`intro: the card shows the flow's title; give "title"`},
		{"unknown card key", func() obj { s := goodSpec(); s["intro"] = obj{"sumary": "x"}; return s }(), exitUsage,
			`intro.sumary: unknown key (did you mean "summary"?)`},
		{"card of the wrong type", func() obj { s := goodSpec(); s["outro"] = 3; return s }(), exitUsage,
			"outro: must be true, false or an object, got a number"},
		{"impact wider than the card", func() obj {
			s := goodSpec()
			s["outro"] = true
			s["steps"] = []any{obj{"kind": "term", "file": "session.txt", "impact": strings.Repeat("palabra ", 30)}}
			return s
		}(), exitUsage, "steps[0].impact: is wider than the card's"},
		{"verdict wider than the card", func() obj { s := goodSpec(); s["outro"] = obj{"verdict": strings.Repeat("palabra ", 30)}; return s }(), exitUsage,
			"outro.verdict: is wider than the card's"},
		{"unknown theme", func() obj { s := goodSpec(); s["theme"] = "nope"; return s }(), exitUsage, `theme: unknown "nope" (valid: `},
		{"bad hold", func() obj { s := goodSpec(); s["hold"] = 99; return s }(), exitUsage, `hold: must be 0.2 to 60 seconds`},
		{"bad loop", func() obj { s := goodSpec(); s["loop"] = -1; return s }(), exitUsage, `loop: must be 0 (forever)`},
		{"combined capture without kind", step(obj{"file": "req.http"}), exitUsage, `in "file" takes "kind": "http"`},
		{"kind echoed as typed", step(obj{"kind": "VIDEO", "file": "a.mp4"}), exitUsage, `got "VIDEO"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeSpec(t, dir, "bad.json", tc.spec)
			code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "bad.json", "-o", "x.gif", "--json")
			if code != tc.code {
				t.Fatalf("exit %d, want %d\n%s%s", code, tc.code, stdout, stderr)
			}
			rep := decodeReport(t, stdout)
			if rep.Error == nil || !strings.Contains(rep.Error.Message, tc.want) {
				t.Fatalf("error = %+v, want it to contain %q", rep.Error, tc.want)
			}
			if strings.Contains(stdout+stderr, specSecret) {
				t.Error("the refusal carries the spec's secret")
			}
		})
	}
	if _, err := os.Stat(filepath.Join(dir, "x.gif")); err == nil {
		t.Error("a refused spec wrote the GIF")
	}
}

// A good spec writes the GIF; the report says what each step read, played
// and said, and no channel carries a needle.
func TestFlowSpecWritesTheGIFAndReportsIt(t *testing.T) {
	dir := specDir(t)
	writeSpec(t, dir, "flow.json", goodSpec())
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.gif", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	data, err := os.ReadFile(filepath.Join(dir, "poc.gif"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{specSecret, "tok_A1B2C3D4E5F6G7H8"} {
		if strings.Contains(stdout, s) || strings.Contains(stderr, s) || bytes.Contains(data, []byte(s)) {
			t.Errorf("%s leaks into the report, stderr or the GIF", s)
		}
	}
	if len(rep.Steps) != 3 || rep.Frames < 20 || rep.DurationMS < 5000 || rep.OutputSHA256 != sha256Hex(data) {
		t.Fatalf("report: %d steps, %d frames, %d ms", len(rep.Steps), rep.Frames, rep.DurationMS)
	}
	kinds := []string{rep.Steps[0].Kind, rep.Steps[1].Kind, rep.Steps[2].Kind}
	anims := []string{rep.Steps[0].Animate, rep.Steps[1].Animate, rep.Steps[2].Animate}
	if !slices.Equal(kinds, []string{"http", "snap", "term"}) || !slices.Equal(anims, []string{"send", "reveal", "type"}) {
		t.Errorf("kinds %v, animations %v", kinds, anims)
	}
	h := rep.Steps[0]
	if len(h.Sources) != 2 || h.Sources[1].Name != "response" || h.Sources[1].SHA256 != sha256Hex([]byte(strings.ReplaceAll(specRes, "tok_A1B2C3D4E5F6G7H8", "<redacted>"))) {
		t.Errorf("http sources = %+v", h.Sources)
	}
	if h.Sources[0].SHA256 == sha256Hex([]byte(specReq)) {
		t.Error("the request is hashed with its secret in clear")
	}
	// The secret is S1, first boxed in the request; the token S2, in the
	// response: the effect's narration names it the same.
	if want := "The client sends its secret <redacted S1>."; len(h.Narration) != 2 || h.Narration[0] != want {
		t.Errorf("narration = %q", h.Narration)
	}
	if rep.Steps[2].Narration[0] != "With <redacted S2> anyone lists the admins." {
		t.Errorf("a pattern match stays in the narration: %q", rep.Steps[2].Narration)
	}
	if *h.Redactions != 2 || rep.Redactions < 3 || len(h.Marks) != 1 || h.Marks[0].Matches != 1 {
		t.Errorf("redactions %d / %d, marks %+v", *h.Redactions, rep.Redactions, h.Marks)
	}
	var names []string
	for _, p := range h.Phases {
		names = append(names, p.Name)
	}
	if strings.Join(names, ",") != "request,send,response,marks,hold" || h.Phases[2].Beat != 1 {
		t.Errorf("phases %+v", h.Phases)
	}
	if rep.Steps[0].StartMS == nil || *rep.Steps[0].StartMS != 0 || !strings.Contains(stdout, `"start_ms": 0,`) {
		t.Errorf("step 1 has no start_ms 0")
	}
	if *rep.Steps[1].StartMS <= *rep.Steps[0].StartMS+rep.Steps[0].DurationMS-1 {
		t.Errorf("step 2 starts at %d, before step 1 ends", *rep.Steps[1].StartMS)
	}
	comment := strings.Join(gifComments(t, data), "\n")
	for _, k := range []string{"taker:sha256:spec=", "taker:sha256:step1:request=", "taker:sha256:step3:transcript="} {
		if !strings.Contains(comment, k) {
			t.Errorf("GIF comment has no %s:\n%s", k, comment)
		}
	}
	// A pattern of the spec that no step holds is said once, not per step.
	s := goodSpec()
	s["redact"] = []any{specSecret, "never-there-123"}
	writeSpec(t, dir, "flow2.json", s)
	_, stdout, _ = runTaker(t, dir, "flow", "--spec", "flow2.json", "-o", "poc2.gif", "--json", "--dry-run")
	rep = decodeReport(t, stdout)
	n := 0
	for _, w := range rep.Warnings {
		if strings.Contains(w, "matched nothing") {
			n++
			if !strings.Contains(w, "in any step") {
				t.Errorf("per-step warning for a spec needle: %q", w)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d matched-nothing warnings, want 1: %q", n, rep.Warnings)
	}
	if _, err := os.Stat(filepath.Join(dir, "poc2.gif")); err == nil || !rep.DryRun {
		t.Error("--dry-run wrote the GIF")
	}
}

// Relative paths start at the spec's directory, wherever taker runs; a
// spec on stdin starts at the working directory.
func TestFlowSpecPaths(t *testing.T) {
	dir := specDir(t)
	sub := filepath.Join(dir, "case")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"req.http", "res.http", "session.txt"} {
		if err := os.Rename(filepath.Join(dir, f), filepath.Join(sub, f)); err != nil {
			t.Fatal(err)
		}
	}
	spec := obj{"steps": []any{
		obj{"kind": "http", "request": "req.http", "response": "res.http", "redact": specSecret},
		obj{"kind": "term", "file": "session.txt"},
	}}
	writeSpec(t, sub, "flow.json", spec)
	if code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "case/flow.json", "-o", "a.gif", "--dry-run", "--json"); code != 0 {
		t.Fatalf("spec in a subdirectory: exit %d\n%s%s", code, stdout, stderr)
	}
	data, _ := os.ReadFile(filepath.Join(sub, "flow.json"))
	self, _ := os.Executable()
	cmd := exec.Command(self, "flow", "--spec", "-", "-o", "b.gif", "--dry-run", "--json")
	cmd.Dir, cmd.Stdin = sub, bytes.NewReader(data)
	cmd.Env = append(os.Environ(), takerMainEnv+"=1")
	if out, err := cmd.Output(); err != nil {
		t.Fatalf("spec on stdin: %v\n%s", err, out)
	}
	cmd = exec.Command(self, "flow", "--spec", "-", "-o", "b.gif", "--dry-run", "--json")
	cmd.Dir, cmd.Stdin = dir, bytes.NewReader(data)
	cmd.Env = append(os.Environ(), takerMainEnv+"=1")
	if err := cmd.Run(); err == nil {
		t.Fatal("spec on stdin resolved paths somewhere other than the working directory")
	}
}

// A step's settled image is the PNG its own command writes: same code,
// same flags, same pixels. The layers it plays from have the same size.
func TestFlowSpecStepIsItsCommandsImage(t *testing.T) {
	dir := specDir(t)
	cases := []struct {
		step obj
		args []string
	}{
		{obj{"kind": "http", "request": "req.http", "response": "res.http", "mark": `"scope": "write:admin"`, "caption": "admin scope"},
			[]string{"http", "--flat", "-r", "req.http", "-s", "res.http", "-m", `"scope": "write:admin"`, "--redact", specSecret, "-L", "admin scope"}},
		{obj{"kind": "snap", "file": "token.py", "hl": "2", "chrome": "window"},
			[]string{"token.py", "-H", "2", "--chrome", "window", "--redact", specSecret}},
		{obj{"kind": "term", "file": "session.txt", "mark": `"role": "admin"`},
			[]string{"term", "session.txt", "-m", `"role": "admin"`, "--redact", specSecret}},
	}
	for i, tc := range cases {
		code, _, stderr := runTaker(t, dir, append(tc.args, "-o", "cmd.png")...)
		if code != 0 {
			t.Fatalf("case %d: %v: exit %d: %s", i, tc.args, code, stderr)
		}
		f, err := os.Open(filepath.Join(dir, "cmd.png"))
		if err != nil {
			t.Fatal(err)
		}
		want, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		writeSpec(t, dir, "one.json", obj{"redact": specSecret, "steps": []any{tc.step}})
		data, _ := os.ReadFile(filepath.Join(dir, "one.json"))
		sp, err := parseFlowSpec(data, dir)
		if err != nil {
			t.Fatal(err)
		}
		rep := newReporter("", "flow")
		rep.quiet = true
		theme := render.Themes["vscode-dark"]
		ss, _, code := buildSpecStep(sp, &sp.Steps[0], 0, &flowOpts{theme: theme, themeName: "vscode-dark", lang: "en"},
			filepath.Join(dir, "x.gif"), rep, nil, map[string]bool{})
		if ss == nil {
			t.Fatalf("case %d: build failed with %d: %+v", i, code, rep.rep.Error)
		}
		// The flow declares the redactions in its band, not in the
		// footnote: everything down to the panes' bottom is the same.
		if ss.Geo == nil || !samePane(ss.Final, want, ss.Geo) {
			t.Errorf("case %d (%s): the step's image differs from `taker %s`", i, sp.Steps[0].Kind, strings.Join(tc.args, " "))
		}
		if ss.NoMarks == nil || ss.Blank == nil || ss.NoMarks.Rect != ss.Final.Rect || ss.Blank.Rect != ss.Final.Rect || ss.Geo == nil {
			t.Errorf("case %d: layers missing or of another size", i)
		}
	}
}

// samePane compares a and b above the bottom of geo's panes, where a
// footnote starts.
func samePane(a *image.NRGBA, b image.Image, geo *render.Geometry) bool {
	bottom := 0
	for _, p := range geo.Panels {
		bottom = max(bottom, p.Rect.Max.Y)
	}
	if bottom == 0 || a.Rect.Dx() != b.Bounds().Dx() || a.Rect.Dy() < bottom || b.Bounds().Dy() < bottom {
		return false
	}
	r := image.Rect(0, 0, a.Rect.Dx(), bottom)
	return samePixels(a.SubImage(r).(*image.NRGBA), cropTo(b, r))
}

func cropTo(b image.Image, r image.Rectangle) image.Image {
	out := image.NewNRGBA(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			out.Set(x, y, b.At(x, y))
		}
	}
	return out
}

func samePixels(a *image.NRGBA, b image.Image) bool {
	if a.Rect != b.Bounds() {
		return false
	}
	for y := a.Rect.Min.Y; y < a.Rect.Max.Y; y++ {
		for x := a.Rect.Min.X; x < a.Rect.Max.X; x++ {
			r, g, bb, al := b.At(x, y).RGBA()
			c := a.NRGBAAt(x, y)
			cr, cg, cb, ca := c.RGBA()
			if r != cr || g != cg || bb != cb || al != ca {
				return false
			}
		}
	}
	return true
}

// --example-spec prints a spec the parser takes as it is.
func TestFlowExampleSpecParses(t *testing.T) {
	code, stdout, _ := runTaker(t, t.TempDir(), "flow", "--example-spec")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	sp, err := parseFlowSpec([]byte(stdout), ".")
	if err != nil {
		t.Fatalf("the example spec does not parse: %v", err)
	}
	kinds := map[string]bool{}
	for _, s := range sp.Steps {
		kinds[s.Kind] = true
	}
	if len(kinds) != 3 || sp.Lang != "en" || len(sp.Redact) == 0 {
		t.Errorf("the example covers kinds %v", kinds)
	}
}

// PNG mode takes --say, one per image; --spec takes no images.
func TestFlowSay(t *testing.T) {
	dir := t.TempDir()
	imgs := flowSteps(t, dir)
	code, stdout, stderr := runTaker(t, dir, "flow", imgs[0], imgs[1], imgs[2], "--say", "First the token.", "--say", "Then the admin call.",
		"-o", "say.gif", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	if len(rep.Steps) != 3 || len(rep.Steps[0].Narration) != 1 || rep.Steps[2].Narration != nil || rep.Steps[0].DurationMS == 0 {
		t.Errorf("steps = %+v", rep.Steps)
	}
	for _, tc := range [][]string{
		{"flow", imgs[0], imgs[1], "--say", "a", "--say", "b", "--say", "c", "-o", "x.gif", "--json"},
		{"flow", imgs[0], imgs[1], "--say", "", "-o", "x.gif", "--json"},
		{"flow", "--spec", "s.json", imgs[0], "-o", "x.gif", "--json"},
	} {
		if code, stdout, _ := runTaker(t, dir, tc...); code != exitUsage {
			t.Errorf("%v: exit %d, want %d\n%s", tc, code, exitUsage, stdout)
		}
	}
}

// An image step plays a PNG as it is; the TOON report lists the steps as
// items, each with its sources.
func TestFlowSpecImageStepAndTOON(t *testing.T) {
	dir := specDir(t)
	imgs := flowSteps(t, dir)
	writeSpec(t, dir, "flow.json", obj{"steps": []any{
		obj{"kind": "image", "file": imgs[1], "say": "A PNG taker wrote before."},
		obj{"kind": "term", "file": "session.txt", "say": "Then the call."},
	}})
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "i.gif", "--toon", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	for _, want := range []string{"steps[2]:", "kind: image", "animate: none", "kind: term", "animate: type", "sha256:", "image,2.png,"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("toon report has no %q\n%s", want, stdout)
		}
	}
}

// Narration is matched the way the images are: the text and the needles go
// through the same normalization, so an invisible character on either side,
// or an accent typed another way, does not let a secret through.
func TestFlowSpecNarrationNormalized(t *testing.T) {
	dir := specDir(t)
	const plain = "SuperS3cretValue99"
	writeFiles(t, dir, map[string]string{"s.txt": "$ echo hi\nhi\n"})
	for _, tc := range []struct {
		name, needle, say, value string
	}{
		{"ZWSP in the narration", plain, "zwsp: SuperS3cret\u200bValue99 end", plain},
		{"soft hyphen in the narration", plain, "shy: Super\u00adS3cretValue99 end", plain},
		{"ZWSP in the needle", "SuperS3cret\u200bValue99", "plain SuperS3cretValue99 end", plain},
		{"decomposed needle", "contrasen\u0303aSecreta1", "la clave es contrase\u00f1aSecreta1", "contrase\u00f1aSecreta1"},
		{"decomposed narration", "contrase\u00f1aSecreta1", "la clave es contrasen\u0303aSecreta1", "contrase\u00f1aSecreta1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeSpec(t, dir, "n.json", obj{"redact": []any{tc.needle}, "steps": []any{
				obj{"label": "A", "kind": "term", "file": "s.txt", "say": tc.say}}})
			code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "n.json", "-o", "n.gif", "--json", "--dry-run")
			if code != 0 {
				t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
			}
			rep := decodeReport(t, stdout)
			if n := rep.Steps[0].Narration; len(n) != 1 || !strings.Contains(n[0], "<redacted S1>") {
				t.Errorf("narration = %q", n)
			}
			for _, v := range []string{tc.value, "SuperS3cret", "Value99", "Secreta1"} {
				if strings.Contains(stdout+stderr, v) {
					t.Errorf("output carries %q", v)
				}
			}
		})
	}
}

// The title from the command line is checked like the spec's.
func TestFlowSpecTitleFlagRefused(t *testing.T) {
	dir := specDir(t)
	writeSpec(t, dir, "flow.json", goodSpec())
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "flow.json", "--title", "via tok_A1B2C3D4E5F6G7H8", "-o", "t.gif", "--json")
	rep := decodeReport(t, stdout)
	if code != exitUsage || rep.Error == nil || !strings.HasPrefix(rep.Error.Message, "--title: holds a value") {
		t.Fatalf("exit %d, error %+v", code, rep.Error)
	}
	if strings.Contains(stdout+stderr, "tok_A1B2C3D4E5F6G7H8") {
		t.Error("the refusal echoes the title")
	}
}

// A sent request with two labels takes two stages; beats tied to moments
// start there; the next default label counts stages, in the spec's
// language; the dry run says where it would write and what.
func TestFlowSpecStagesAndBeats(t *testing.T) {
	dir := specDir(t)
	s := goodSpec()
	steps := s["steps"].([]any)
	h := steps[0].(obj)
	delete(h, "label")
	h["labels"] = []any{"Petición", "Respuesta"}
	h["say"] = []any{"Pide un token.", obj{"text": "El token trae write:admin.", "at": "marks"}, obj{"text": "Y tarda poco.", "at": "hold"}}
	delete(steps[1].(obj), "label")
	writeSpec(t, dir, "flow.json", s)
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "st.gif", "--json", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	r0 := rep.Steps[0]
	if !slices.Equal(r0.Labels, []string{"Petición", "Respuesta"}) || r0.Label != "Petición" || rep.Steps[1].Label != "Paso 3" {
		t.Errorf("labels %q / %q / %q", r0.Labels, r0.Label, rep.Steps[1].Label)
	}
	var got []string
	for _, p := range r0.Phases {
		got = append(got, p.Name+"/"+strconv.Itoa(p.Beat))
	}
	if strings.Join(got, ",") != "request/0,send/-1,response/-1,marks/1,hold/2" {
		t.Errorf("phases %v", got)
	}
	if !rep.DryRun || rep.Output != "st.gif" || !strings.Contains(stderr, "would write a ") || !strings.Contains(stderr, " GIF") {
		t.Errorf("dry run: output %q, dry_run %v, stderr %q", rep.Output, rep.DryRun, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "st.gif")); err == nil {
		t.Error("the dry run wrote the GIF")
	}
}

// A spec needle never reaches an image step's pixels, and the run says so;
// elapsed_ms with no chip to show it is said too.
func TestFlowSpecSaysWhatItCannotDo(t *testing.T) {
	dir := specDir(t)
	imgs := flowSteps(t, dir)
	writeSpec(t, dir, "flow.json", obj{"redact": []any{specSecret}, "steps": []any{
		obj{"kind": "image", "file": imgs[1]},
		obj{"kind": "http", "request": "req.http", "elapsed_ms": 10},
		obj{"kind": "http", "response": "res.http", "elapsed_ms": 12},
	}})
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "w.gif", "--json", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	all := strings.Join(rep.Warnings, "\n")
	for _, want := range []string{"spec redact does not apply to image step 1", "render it with --redact first",
		"steps[1].elapsed_ms: no status chip shows it"} {
		if !strings.Contains(all, want) {
			t.Errorf("no warning %q in\n%s", want, all)
		}
	}
	if strings.Contains(all, "steps[2].elapsed_ms") {
		t.Errorf("a response shown alone has its chip:\n%s", all)
	}
}

// --spec-help names every key the parser takes.
func TestFlowSpecHelpNamesEveryKey(t *testing.T) {
	code, stdout, _ := runTaker(t, t.TempDir(), "flow", "--spec-help")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	keys := slices.Concat(specTopKeys, specCommonKeys)
	for _, k := range specKindKeys {
		keys = append(keys, k...)
	}
	for _, k := range keys {
		if !regexp.MustCompile(`(^|[\s,])` + regexp.QuoteMeta(k) + `([\s,]|$)`).MatchString(stdout) {
			t.Errorf("--spec-help does not name %q", k)
		}
	}
	for _, m := range []string{"request", "send", "response", "reveal", "marks", "cmd:N", "show", "hold"} {
		if !strings.Contains(stdout, m) {
			t.Errorf("--spec-help does not name the moment %q", m)
		}
	}
}

// "provenance" turns the outro's footnote off; it takes only a boolean.
func TestFlowSpecProvenance(t *testing.T) {
	for _, tc := range []struct {
		val  any
		want bool
	}{{nil, false}, {true, false}, {false, true}} {
		s := goodSpec()
		if tc.val != nil {
			s["provenance"] = tc.val
		}
		data, _ := json.Marshal(s)
		sp, err := parseFlowSpec(data, t.TempDir())
		if err != nil || sp.NoProvenance != tc.want {
			t.Errorf("provenance %v: NoProvenance %v, err %v", tc.val, sp != nil && sp.NoProvenance, err)
		}
	}
	s := goodSpec()
	s["provenance"] = "no"
	data, _ := json.Marshal(s)
	if _, err := parseFlowSpec(data, t.TempDir()); err == nil || !strings.Contains(err.Error(), "provenance: must be true or false") {
		t.Errorf("a string provenance: %v", err)
	}
}

// "captured_at" takes an RFC 3339 UTC time; the stamp and the outro's
// footnote end with it, to the minute.
func TestFlowSpecCapturedAt(t *testing.T) {
	for _, tc := range []struct {
		val any
		err bool
	}{{"2026-11-27T14:03:09Z", false}, {"2026-11-27T14:03:09-05:00", true}, {"2026-11-27 14:03", true}, {12, true}} {
		s := goodSpec()
		s["captured_at"] = tc.val
		data, _ := json.Marshal(s)
		sp, err := parseFlowSpec(data, t.TempDir())
		if (err != nil) != tc.err {
			t.Errorf("captured_at %v: err %v", tc.val, err)
			continue
		}
		if err == nil && sp.CapturedAt.Format(time.RFC3339) != "2026-11-27T14:03:09Z" {
			t.Errorf("captured_at %v: %v", tc.val, sp.CapturedAt)
		}
	}
	at := time.Date(2026, 11, 27, 14, 3, 9, 0, time.UTC)
	if got := capturedNote("es", at); got != " · captura 2026-11-27 14:03 UTC" {
		t.Errorf("es note %q", got)
	}
	if got := capturedNote("en", at); got != " · captured 2026-11-27 14:03 UTC" {
		t.Errorf("en note %q", got)
	}
	if got := footDate("2026-11-28T17:49:14Z"); got != "2026-11-28 17:49 UTC" {
		t.Errorf("footDate = %q", got)
	}
	if got := footDate("dev"); got != "dev" {
		t.Errorf("footDate kept = %q", got)
	}
	if capturedNote("en", time.Time{}) != "" {
		t.Errorf("a note without a time")
	}
}

// A pin names a mark by its flow-wide letter or by its number in the step,
// to the same frames; the caption cites the letter. A snap step's whole-line
// highlight takes no letter, so the effect's mark is B.
func TestFlowPinLetters(t *testing.T) {
	dir := specDir(t)
	run := func(name string, pin0, pin2 any) Report {
		s := goodSpec()
		steps := s["steps"].([]any)
		steps[0].(obj)["say"] = []any{"The client sends its secret.", obj{"text": "The server answers with write:admin.", "pin": pin0, "style": "callout"}}
		steps[2].(obj)["say"] = []any{obj{"text": "Anyone lists the admins.", "pin": pin2, "focus": true}}
		writeSpec(t, dir, name+".json", s)
		code, stdout, stderr := runTaker(t, dir, "flow", "--spec", name+".json", "-o", name+".gif", "--json")
		if code != 0 {
			t.Fatalf("%s: exit %d\n%s%s", name, code, stdout, stderr)
		}
		return decodeReport(t, stdout)
	}
	rep := run("letters", "A", "B")
	run("numbers", 1, 1)
	frames := func(name string) [][]uint8 {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		g, err := gif.DecodeAll(f)
		if err != nil {
			t.Fatal(err)
		}
		var out [][]uint8
		for _, im := range g.Image {
			out = append(out, im.Pix)
		}
		return out
	}
	// The files differ only in the comment that names the spec's hash.
	if a, b := frames("letters.gif"), frames("numbers.gif"); len(a) == 0 || !reflect.DeepEqual(a, b) {
		t.Error("pin by letter and pin by number play different frames")
	}
	if !strings.Contains(rep.Description, "write:admin (marca A).") || !strings.Contains(rep.Description, "admins (marca B).") {
		t.Errorf("description %q", rep.Description)
	}
	// The resolve data names what each beat points at, with the text as
	// drawn and no secret in it.
	r0, r2 := rep.Steps[0].Resolve, rep.Steps[2].Resolve
	if r0 == nil || r2 == nil || len(r0.Marks) != 1 || r0.Marks[0].Letter != "A" || r0.Marks[0].Text != `"scope": "write:admin"` || r0.Marks[0].Line == 0 {
		t.Fatalf("step 1 resolve %+v", r0)
	}
	if b := r0.Beats[1]; b.Pin == nil || b.Pin.Letter != "A" || b.Style != "callout" || b.Moment == "" || b.EndMS <= b.StartMS || b.StartMS < r0.Beats[0].EndMS {
		t.Errorf("step 1 beat 2 %+v", b)
	}
	if b := rep.Steps[1].Resolve; len(b.Marks) != 0 {
		t.Errorf("a whole-line highlight resolved to marks %+v", b.Marks)
	}
	if len(r2.Marks) != 1 || r2.Marks[0].Letter != "B" || r2.Beats[0].Pin == nil || r2.Beats[0].Pin.Letter != "B" {
		t.Errorf("step 3 resolve %+v", r2)
	}
	raw, _ := json.Marshal(rep.Steps)
	if bytes.Contains(raw, []byte(specSecret)) {
		t.Error("the resolve data leaks the secret")
	}
}

// The description names an HTTP step's endpoint, without its query, and
// says nothing when a needle touches the request line.
func TestHTTPTarget(t *testing.T) {
	lits := []string{"sk_live_1"}
	res := []*regexp.Regexp{regexp.MustCompile(`tok_[a-z]+`)}
	for _, c := range []struct{ req, want string }{
		{"POST /oauth2/token HTTP/1.1\r\nHost: a.test\r\n\r\nx=1", "POST /oauth2/token"},
		{"GET /v1/users?key=abc#top HTTP/1.1\nHost: a.test", "GET /v1/users"},
		{"GET https://a.test/v1/me HTTP/1.1", "GET /v1/me"},
		{"GET https://a.test HTTP/1.1", "GET /"},
		{"GET /reset/sk_live_1 HTTP/1.1", ""},
		{"GET /x?t=tok_abc HTTP/1.1", ""},
		{"get /x HTTP/1.1", ""},
		{"{\"a\": 1}", ""},
		{"", ""},
	} {
		if got := httpTarget(c.req, lits, res); got != c.want {
			t.Errorf("httpTarget(%q) = %q, want %q", c.req, got, c.want)
		}
	}
}
