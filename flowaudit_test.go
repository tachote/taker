package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/tachote/taker/render"
)

// auditRun runs a flow spec with --json and keyframes and returns the exit
// code, the report text, stderr and every text the outputs carry (the GIF
// comment and the report), so a test can look for a secret anywhere.
func auditRun(t *testing.T, dir string, spec any, extra ...string) (int, Report, string, string) {
	t.Helper()
	writeSpec(t, dir, "spec.json", spec)
	args := append([]string{"flow", "--spec", "spec.json", "-o", "o.gif", "--keyframes", "kf", "--json"}, extra...)
	code, stdout, stderr := runTaker(t, dir, args...)
	all := stdout + "\n" + stderr
	var rep Report
	if code == 0 {
		rep = decodeReport(t, stdout)
		data, err := os.ReadFile(filepath.Join(dir, "o.gif"))
		if err != nil {
			t.Fatal(err)
		}
		all += "\n" + strings.Join(gifComments(t, data), "\n")
	}
	return code, rep, stderr, all
}

func noSecret(t *testing.T, all string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(all, s) {
			t.Errorf("output carries %q:\n%s", s, all)
		}
	}
}

// Audit t4: each entry of a spec's redact_re is one pattern. The comma
// rejoin glued the two below into one regex that matched nothing.
func TestFlowSpecRedactReKeepsPatternsApart(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"req.http": "GET /me HTTP/1.1\nHost: api.example.test\n\n",
		"res.http": "HTTP/1.1 200 OK\nContent-Type: application/json\n\n{\"user\":\"ana\",\"secret\":\"PWSECRET42\"}\nAuthorization: Bearer TOKSECRETXYZ\n",
	})
	code, rep, stderr, all := auditRun(t, dir, obj{
		"title":     "Fused",
		"redact_re": []any{`"secret":"[^"]+"}`, `Bearer [A-Za-z0-9]+`},
		"steps": []any{obj{"kind": "http", "request": "req.http", "response": "res.http",
			"say": "The body carries Bearer TOKSECRETXYZ."}},
	})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if rep.Redactions < 2 || rep.Steps[0].Redactions == nil || *rep.Steps[0].Redactions < 2 {
		t.Errorf("redactions = %d, want both patterns to box", rep.Redactions)
	}
	if len(rep.Warnings) != 0 {
		t.Errorf("warnings = %q", rep.Warnings)
	}
	noSecret(t, all, "PWSECRET42", "TOKSECRETXYZ")
}

// Audit t1: a value one step redacts is hidden in every step. The term
// step below names no redact of its own and showed the token in clear.
func TestFlowSpecStepRedactAppliesToEveryStep(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"req.http":    "GET /admin HTTP/1.1\nHost: api.example.test\nAuthorization: Bearer ZQSECRETAAA111\n\n",
		"res.http":    "HTTP/1.1 200 OK\nContent-Type: application/json\n\n{\"role\": \"admin\"}\n",
		"session.txt": "$ curl -H 'Authorization: Bearer ZQSECRETAAA111' https://api.example.test/admin\n{\"role\": \"admin\"}\n",
		"app.py":      "TOKEN = \"ZQSECRETAAA111\"\nOTHER = \"ZQPATTERN999\"\n",
	})
	code, rep, stderr, all := auditRun(t, dir, obj{
		"title": "Cross step",
		"steps": []any{
			obj{"kind": "http", "request": "req.http", "response": "res.http", "redact": "ZQSECRETAAA111",
				"caption": "Sent with ZQPATTERN999", "say": "The client sends its token."},
			obj{"kind": "term", "file": "session.txt", "title": "uses ZQSECRETAAA111", "say": "Then it calls admin."},
			obj{"kind": "snap", "file": "app.py", "redact_re": "ZQPATTERN[0-9]+", "say": "The code holds both."},
		},
	})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	// http: the header; term: the command; snap: both lines. A caption
	// or a title shows <redacted> in place of the value.
	for i, want := range []int{1, 1, 2} {
		if r := rep.Steps[i].Redactions; r == nil || *r < want {
			t.Errorf("step %d redactions = %d, want >= %d", i+1, deref(r), want)
		}
	}
	if len(rep.Warnings) != 0 {
		t.Errorf("warnings = %q", rep.Warnings)
	}
	noSecret(t, all, "ZQSECRETAAA111", "ZQPATTERN999")
}

func deref(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}

// Audit t2/spec3: the pane boxes "HTTP/1.1 302 ZQSTATUSSECRET" whole, so
// the chip must not print "302 ZQSTATUSSECRET". The status alone does not
// match the pattern, which is how it got through.
func TestChipStatusChecksTheWholeStartLine(t *testing.T) {
	re := func(p string) []*regexp.Regexp { return []*regexp.Regexp{regexp.MustCompile(p)} }
	for _, tc := range []struct {
		res  string
		lits []string
		re   []*regexp.Regexp
		want string
	}{
		{"HTTP/1.1 302 ZQSTATUSSECRET\nLocation: /next\n", nil, re(`HTTP/1\.1 \d+ \S+`), ""},
		{"HTTP/1.1 302 ZQSTATUSSECRET\n", []string{"1.1 302"}, nil, ""},
		{"HTTP/1.1 302 ZQSTATUSSECRET\n", []string{"SECRET\n"}, nil, ""},
		{"\r\nHTTP/1.1 200 OK\r\nX: OKAY\r\n", nil, re(`OK\r\nX`), ""},
		{"HTTP/1.1 200 OK\nX-Token: abc\n", nil, re(`abc`), "200 OK"},
		{"HTTP/1.1 200 OK\n", []string{"HTTP/1.1"}, nil, "200 OK"},
		{"HTTP/1.1 200 OK\n", nil, nil, "200 OK"},
	} {
		if got := chipStatus(tc.res, tc.lits, tc.re); got != tc.want {
			t.Errorf("chipStatus(%q, %q, %v) = %q, want %q", tc.res, tc.lits, tc.re, got, tc.want)
		}
	}
}

func TestFlowSpecChipHidesARedactedStatus(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"req.http":  "GET /go HTTP/1.1\nHost: api.example.test\n\n",
		"res3.http": "HTTP/1.1 302 ZQSTATUSSECRET\nLocation: /next\n\n",
	})
	for _, tc := range []struct {
		redactRe string
		want     string
	}{
		{`HTTP/1\.1 \d+ \S+`, ""},
		{`Location: \S+`, "302 ZQSTATUSSECRET"},
	} {
		spec := []byte(`{"title": "Chip", "redact_re": [` + strconv.Quote(tc.redactRe) + `], "steps": [{"kind": "http", "request": "req.http", "response": "res3.http", "say": "Sent."}]}`)
		ss := specStepFor(t, dir, spec)
		if ss.Status != tc.want {
			t.Errorf("redact_re %q: chip status = %q, want %q", tc.redactRe, ss.Status, tc.want)
		}
	}
}

// specStepFor builds a spec's first step the way runFlowSpec does, needles
// first, and returns what the story plays.
func specStepFor(t *testing.T, dir string, spec []byte) *render.StoryStep {
	t.Helper()
	sp, err := parseFlowSpec(spec, dir)
	if err != nil {
		t.Fatal(err)
	}
	rep := newReporter("", "flow")
	rep.quiet = true
	lits, pats := specNeedles(spec)
	rep.setSecretsAll(slices.Concat(lits, pats), lits)
	for _, p := range pats {
		rep.secretRes = append(rep.secretRes, regexp.MustCompile(p))
	}
	o := &flowOpts{lang: "en", themeName: "github-dark"}
	ss, _, code := buildSpecStep(sp, &sp.Steps[0], 0, o, filepath.Join(dir, "o.gif"), rep, func(string) bool { return false }, map[string]bool{})
	if ss == nil {
		t.Fatalf("step did not build: exit %d", code)
	}
	return ss
}

// Audit t1: the report kept a step's path, its sources' paths and its mark
// literals as typed, the redacted token in the capture's directory name
// and in the mark included.
func TestFlowReportScrubsStepPathsAndMarks(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "cap-ZQSECRETAAA111"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{
		"cap-ZQSECRETAAA111/req.http": "GET /admin HTTP/1.1\nHost: api.example.test\nAuthorization: Bearer ZQSECRETAAA111\n\n",
		"res.http":                    "HTTP/1.1 200 OK\nContent-Type: application/json\n\n{\"role\": \"admin\"}\n",
		"session.txt":                 "$ curl -H 'Authorization: Bearer ZQSECRETAAA111' https://api.example.test/admin\n{\"role\": \"admin\"}\n",
	})
	code, rep, stderr, all := auditRun(t, dir, obj{
		"title": "Cross step",
		"steps": []any{
			obj{"kind": "http", "request": "cap-ZQSECRETAAA111/req.http", "response": "res.http", "redact": "ZQSECRETAAA111",
				"mark": "Authorization: Bearer ZQSECRETAAA111", "say": "The client sends its token."},
			obj{"kind": "term", "file": "session.txt", "mark": "Bearer ZQSECRETAAA111", "say": "Then it calls admin."},
		},
	})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if len(rep.Steps) != 2 || rep.Steps[0].Path == "" || len(rep.Steps[0].Sources) != 2 || len(rep.Steps[1].Marks) == 0 {
		t.Fatalf("report lacks the step records: %+v", rep.Steps)
	}
	noSecret(t, all, "ZQSECRETAAA111")
}

// Audit t2: a redacted value split over two beats, over a line break, or
// by a zero-width character got past the scrub, which saw no piece that
// held it whole. A split is refused unechoed; a ZWSP is normalized away
// and the whole value boxed.
func TestFlowSpecRefusesSplitSecrets(t *testing.T) {
	const secret = "ZQSECRETAAA111"
	base := func() (string, obj) {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{
			"req.http":    "GET /me HTTP/1.1\nHost: api.example.test\n\n",
			"res.http":    "HTTP/1.1 200 OK\nContent-Type: text/plain\n\nhello\n",
			"session.txt": "$ id\nuid=1000\n",
		})
		return dir, obj{"title": "Split", "redact": []any{secret},
			"steps": []any{obj{"kind": "http", "request": "req.http", "response": "res.http", "say": "Sent."}}}
	}
	for _, tc := range []struct {
		name string
		step obj
		at   string
	}{
		{"beats", obj{"say": []any{"The token is ZQSECRET", "AAA111 in the next beat."}}, "steps[0].say"},
		{"spaced beats", obj{"say": []any{"The token is ZQSECRET ", " AAA111 next."}}, "steps[0].say"},
		{"line break", obj{"say": "Line one ZQSECRET\nAAA111 continues"}, "steps[0].say"},
		{"caption line", obj{"caption": "token ZQSECRET\nAAA111"}, "steps[0].caption"},
		{"title line", obj{"kind": "term", "file": "session.txt", "title": "ZQSECRET\nAAA111", "request": nil, "response": nil}, "steps[0].title"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, spec := base()
			st := spec["steps"].([]any)[0].(obj)
			for k, v := range tc.step {
				if v == nil {
					delete(st, k)
				} else {
					st[k] = v
				}
			}
			code, _, stderr, all := auditRun(t, dir, spec)
			if code != 2 || !strings.Contains(stderr, tc.at+": a value that redact or redact_re hides is split") {
				t.Errorf("exit %d, stderr %q; want 2 naming %s", code, stderr, tc.at)
			}
			noSecret(t, all, "ZQSECRET", "AAA111")
			if _, err := os.Stat(filepath.Join(dir, "o.gif")); err == nil {
				t.Error("a refused spec wrote o.gif")
			}
		})
	}
	t.Run("zwsp caption", func(t *testing.T) {
		dir, spec := base()
		st := spec["steps"].([]any)[0].(obj)
		st["caption"] = "token ZQSECRET\u200bAAA111 here"
		st["say"] = "The token ZQSECRET\u200bAAA111 is sent."
		code, rep, stderr, all := auditRun(t, dir, spec)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		noSecret(t, all, secret, "ZQSECRET\u200bAAA111")
		if !strings.Contains(rep.Steps[0].Narration[0], "<redacted S1>") {
			t.Errorf("narration = %q", rep.Steps[0].Narration)
		}
	})
}

// A caption of a PNG command is drawn the same way: a ZWSP inside a value
// is normalized away and the value scrubbed, and a value split over the
// caption's lines is refused.
func TestCaptionSplitSecretPNG(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.py": "x = 1\n"})
	code, stdout, stderr := runTaker(t, dir, "snap", "a.py", "-o", "a.png", "--redact", "ZQSECRETAAA111", "-L", "token ZQSECRET\nAAA111", "--json")
	if code != 2 || !strings.Contains(stderr, "split over its lines") {
		t.Errorf("split caption: exit %d, stderr %q", code, stderr)
	}
	noSecret(t, stdout+stderr, "ZQSECRET", "AAA111")
	if _, err := os.Stat(filepath.Join(dir, "a.png")); err == nil {
		t.Error("a refused caption wrote a.png")
	}
	// A ZWSP: the caption and the recorded command hide the whole value.
	code, stdout, stderr = runTaker(t, dir, "snap", "a.py", "-o", "b.png", "--redact", "ZQSECRETAAA111", "-L", "token ZQSECRET\u200bAAA111", "--json")
	if code != 0 {
		t.Fatalf("zwsp caption: exit %d, %s", code, stderr)
	}
	png, err := os.ReadFile(filepath.Join(dir, "b.png"))
	if err != nil {
		t.Fatal(err)
	}
	noSecret(t, stdout+stderr+string(png), "ZQSECRET", "AAA111")
}

// Audit t5: a message that quotes a needle with %q escapes it, and the
// escaped form (pa\"ss4242) is not the needle the scrub looked for.
func TestQuotedNeedleIsScrubbed(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.txt": "line one\nline two\n"})
	code, _, stderr, all := auditRun(t, dir, obj{
		"redact": []any{`pa"ss4242`, "ZQéTéSECRET"},
		"steps":  []any{obj{"kind": "snap", "file": "a.txt", "mark": []any{"line", `key=pa"ss4242`, "v=ZQéTéSECRET"}}},
	})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(all, "matched nothing") {
		t.Fatalf("no message names the unmatched mark:\n%s", all)
	}
	noSecret(t, all, "ss4242", "T\u00e9SECRET", `T\u00e9SECRET`, `T\\u00e9SECRET`)
}

// The fail-closed check: a render whose redaction boxes went missing — a
// matching bug, simulated here by dropping the spans after the build — is
// refused with nothing written, for every PNG command and so every flow
// step. The same builds with their boxes pass.
func TestRedactionSelfCheck(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"a.py":     "key = \"ZQSELF0001\"\nx = 1  # ZQSELF0001\n",
		"req.http": "GET / HTTP/1.1\nHost: api.example.test\nX-Key: ZQSELF0001\n\n",
		"res.http": "HTTP/1.1 200 OK\nContent-Type: text/plain\n\ntoken=ZQSELF0002\n",
		"s.txt":    "$ echo ZQSELF0001\nZQSELF0001\n",
	})
	in := func(f string) string { return filepath.Join(dir, f) }
	out := in("o.png")
	type run struct {
		name   string
		render func(drop bool) (bool, string)
	}
	failed := func(rep *reporter) string {
		if rep.rep.Error == nil {
			return ""
		}
		return rep.rep.Error.Message
	}
	runs := []run{
		{"snap", func(drop bool) (bool, string) {
			rep := newReporter("", "snap")
			rep.quiet = true
			c := withDefaults(&SnapCmd{})
			c.File, c.Output, c.Redact = in("a.py"), out, []string{"ZQSELF0001"}
			b, _ := buildSnap(c, rep, nil)
			if b == nil {
				t.Fatalf("snap build: %s", failed(rep))
			}
			if drop {
				b.cfg.RedactRegions = nil
			}
			img, _ := renderSnap(b, rep)
			return img != nil, failed(rep)
		}},
		{"http", func(drop bool) (bool, string) {
			rep := newReporter("", "http")
			rep.quiet = true
			c := withDefaults(&HTTPCmd{})
			c.Request, c.Response, c.Output = in("req.http"), in("res.http"), out
			c.Redact, c.RedactRe = []string{"ZQSELF0001"}, []string{`ZQSELF[0-9]+`}
			b, _ := buildHTTP(c, rep, nil)
			if b == nil {
				t.Fatalf("http build: %s", failed(rep))
			}
			if drop {
				b.cfg.RedactRe = nil
			}
			img, _ := renderHTTP(b, rep)
			return img != nil, failed(rep)
		}},
		{"snap keep", func(drop bool) (bool, string) {
			rep := newReporter("", "snap")
			rep.quiet = true
			c := withDefaults(&SnapCmd{})
			c.File, c.Output, c.Redact, c.RedactKeep = in("a.py"), out, []string{"ZQSELF0001"}, 4
			b, _ := buildSnap(c, rep, nil)
			if b == nil {
				t.Fatalf("snap build: %s", failed(rep))
			}
			if drop {
				b.cfg.RedactRegions = nil
			}
			img, _ := renderSnap(b, rep)
			return img != nil, failed(rep)
		}},
		{"term", func(drop bool) (bool, string) {
			rep := newReporter("", "term")
			rep.quiet = true
			c := withDefaults(&TermCmd{})
			c.File, c.Output, c.Redact = in("s.txt"), out, []string{"ZQSELF0001"}
			tr, _ := buildTerm(c, rep, nil)
			if tr == nil {
				t.Fatalf("term build: %s", failed(rep))
			}
			if drop {
				tr.redact = nil
			}
			img, _ := renderTerminal(tr, rep)
			return img != nil, failed(rep)
		}},
	}
	for _, r := range runs {
		if ok, msg := r.render(false); !ok {
			t.Errorf("%s with its boxes: refused: %s", r.name, msg)
		}
		ok, msg := r.render(true)
		if ok || !strings.Contains(msg, "redaction self-check failed") {
			t.Errorf("%s without its boxes: ok=%v, error %q; want the self-check to refuse it", r.name, ok, msg)
		}
		if strings.Contains(msg, "ZQSELF") {
			t.Errorf("%s: the refusal names the value: %q", r.name, msg)
		}
	}
}

// Honest timing: the chip prints a time only when the spec gives the
// measured elapsed_ms. Left out, the step carries no time, the sending
// chip counts nothing and the settled chip is the bare status.
func TestFlowChipTimeOnlyWhenMeasured(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"req.http": "GET / HTTP/1.1\nHost: api.example.test\n\n",
		"res.http": "HTTP/1.1 200 OK\nContent-Type: text/plain\n\nok\n",
	})
	for _, tc := range []struct {
		extra string
		want  int
	}{{"", -1}, {`, "elapsed_ms": 143`, 143}} {
		spec := []byte(`{"title": "T", "steps": [{"kind": "http", "request": "req.http", "response": "res.http"` + tc.extra + `, "say": "Sent."}]}`)
		if ss := specStepFor(t, dir, spec); ss.ElapsedMS != tc.want || ss.Status != "200 OK" {
			t.Errorf("spec %s: elapsed %d status %q, want %d and 200 OK", tc.extra, ss.ElapsedMS, ss.Status, tc.want)
		}
	}
}
