package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const traceCode = `export async function handler(req, res) {
  const customerId = req.params.id;
  const cards = await getCards(customerId);
  res.json(cards);
}

async function getCards(customerId) {
  const sql = "SELECT * FROM cards WHERE customer = '" + customerId + "'";
  return db.query(sql);
}
`

// traceSpec is a one-step flow that walks traceCode; say replaces its
// beats when given.
func traceSpec(step obj) obj {
	st := obj{"label": "Code", "kind": "snap", "file": "cards.js", "lines": "1-9", "mark": "+ customerId +",
		"taint": []any{"x'OR'1'='1"},
		"say": []any{
			"handler() passes the id to the query.",
			obj{"text": "customerId comes from the URL.", "line": 2, "vars": []any{"customerId = x'OR'1'='1"}},
			obj{"line": 3},
			obj{"text": "It is pasted into the SQL.", "line": 8, "pin": "A",
				"vars": []any{"customerId = x'OR'1'='1", "sql = SELECT * FROM cards WHERE customer = 'x'OR'1'='1'"}},
			obj{"text": "And run as is.", "line": 9, "zoom": true},
		}}
	for k, v := range step {
		st[k] = v
	}
	return obj{"title": "SQLi", "lang": "es", "redact": []any{specSecret}, "steps": []any{st}}
}

func traceDir(t *testing.T) string {
	t.Helper()
	dir := specDir(t)
	writeFiles(t, dir, map[string]string{"cards.js": traceCode})
	return dir
}

// A trace that cannot play is refused before anything renders, naming the
// path and, for a line the snap does not show, the lines it does.
func TestTraceRefusals(t *testing.T) {
	dir := traceDir(t)
	say := func(items ...any) obj { return obj{"say": items} }
	for _, tc := range []struct {
		name string
		spec obj
		want string
	}{
		{"line not shown", traceSpec(obj{"lines": "1-4", "say": []any{obj{"text": "x", "line": 8}}}),
			`steps[0].say[0].line: line 8 is not in the snap, which shows lines 1-4; widen "lines" or "context"`},
		{"line zero", traceSpec(say(obj{"text": "x", "line": 0})), `steps[0].say[0].line`},
		{"at on a stop", traceSpec(say(obj{"text": "x", "line": 2, "at": "reveal"})),
			`steps[0].say[0].at: a trace stop plays once the step is all shown, in turn; drop "at"`},
		{"term line not shown", obj{"steps": []any{obj{"kind": "term", "file": "session.txt", "say": []any{obj{"text": "x", "line": 99}}}}},
			`steps[0].say[0].line: line 99 is not in the transcript, which shows lines 1-`},
		{"pane on a snap", traceSpec(say(obj{"text": "x", "line": 2, "pane": "request"})),
			`steps[0].say[0].pane: names a pane of an http step; a snap step has one`},
		{"pane without line", traceSpec(say(obj{"text": "x", "pane": "request"})),
			`steps[0].say[0].pane: says which pane "line" is read in; needs "line"`},
		{"bad pane", traceSpec(say(obj{"text": "x", "line": 2, "pane": "left"})),
			`steps[0].say[0].pane: must be request or response, got "left"`},
		{"http line without pane", obj{"steps": []any{obj{"kind": "http", "request": "req.http", "response": "res.http", "say": []any{obj{"text": "x", "line": 1}}}}},
			`steps[0].say[0].pane: the step shows a request and a response, each numbered from 1; say which`},
		{"http line not shown", obj{"steps": []any{obj{"kind": "http", "request": "req.http", "response": "res.http", "say": []any{obj{"text": "x", "line": 99, "pane": "response"}}}}},
			`steps[0].say[0].line: line 99 is not in that pane, which shows lines 1-`},
		{"watch without stops", traceSpec(obj{"watch": "inline", "taint": nil, "say": []any{"Just words."}}),
			`steps[0].watch: places the watch values of trace stops, and the step has none`},
		{"bad watch", traceSpec(obj{"watch": "side"}), `steps[0].watch: must be "panel" or "inline", got "side"`},
		{"morph on the first step", traceSpec(obj{"morph": true}), `steps[0].morph: walks in from the snap step before it, and there is none`},
		{"pin off the line", traceSpec(say(obj{"text": "x", "line": 2, "pin": "A"})),
			`steps[0].say[0].pin: the pinned mark is not on line 2, where the stop is`},
		{"taint without stops", traceSpec(say("Just words.")),
			`steps[0].taint: colours the watch values of trace stops, and the step has none`},
		{"vars without line", traceSpec(say(obj{"text": "x", "vars": []any{"a = 1"}})),
			`steps[0].say[0].vars: needs "line"`},
		{"vars not a list", traceSpec(say(obj{"text": "x", "line": 2, "vars": "a = 1"})),
			`steps[0].say[0].vars: must be a list of "name = value" strings, got a string`},
		{"var without =", traceSpec(say(obj{"text": "x", "line": 2, "vars": []any{"a 1 " + specSecret}})),
			`steps[0].say[0].vars[0]: must read "name = value"`},
		{"var without a name", traceSpec(say(obj{"text": "x", "line": 2, "vars": []any{" = 1"}})),
			`steps[0].say[0].vars[0]: must read "name = value"`},
		{"var on two lines", traceSpec(say(obj{"text": "x", "line": 2, "vars": []any{"a = 1\n2"}})),
			`steps[0].say[0].vars[0]: holds a control or private-use character`},
		{"var named twice", traceSpec(say(obj{"text": "x", "line": 2, "vars": []any{"a = 1", "a = 2"}})),
			`steps[0].say[0].vars[1]: has the name of vars[0]`},
		{"empty beat off a stop", traceSpec(say(obj{"text": ""})), `steps[0].say[0].text: is empty; only a trace stop ("line") may be silent`},
		{"secret named", traceSpec(say(obj{"text": "x", "line": 2, "vars": []any{specSecret + " = 1"}})),
			`steps[0].say[0].vars[0]: the name holds a value that redact or redact_re hides`},
		{"secret split into a var", traceSpec(say(obj{"text": "The key starts sk_live_4xT9", "line": 2, "vars": []any{"rest = mK2pQrN8vW1"}})),
			`steps[0].say: a value that redact or redact_re hides is split across beats or lines`},
		{"secret split by a var's =", traceSpec(say(obj{"text": "x", "line": 2, "vars": []any{"sk_live_4xT9 = mK2pQrN8vW1"}})),
			`steps[0].say: a value that redact or redact_re hides is split across beats or lines`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeSpec(t, dir, "bad.json", tc.spec)
			code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "bad.json", "-o", "x.gif", "--json")
			if code != exitUsage {
				t.Fatalf("exit %d, want %d\n%s%s", code, exitUsage, stdout, stderr)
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
}

// A trace plays: the report names each stop's line and its values,
// scrubbed and marked as the author's; the description says the lines.
func TestTraceReport(t *testing.T) {
	dir := traceDir(t)
	s := traceSpec(nil)
	say := s["steps"].([]any)[0].(obj)["say"].([]any)
	say[1].(obj)["vars"] = []any{"customerId = x'OR'1'='1", "token = " + specSecret}
	writeSpec(t, dir, "flow.json", s)
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.gif", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	r := rep.Steps[0].Resolve
	if r == nil || len(r.Beats) != 5 {
		t.Fatalf("resolve %+v", r)
	}
	if b := r.Beats[0]; b.Line != nil || b.Vars != nil {
		t.Errorf("the intro beat is a stop: %+v", b)
	}
	lines := []int{0, 2, 3, 8, 9}
	for j, b := range r.Beats[1:] {
		if b.Line == nil || *b.Line != lines[j+1] {
			t.Errorf("beat %d line %v, want %d", j+1, b.Line, lines[j+1])
		}
		if b.StartMS < r.Beats[j].StartMS {
			t.Errorf("beat %d starts before beat %d", j+1, j)
		}
	}
	if b := r.Beats[1]; len(b.Vars) != 2 || b.Vars[0] != "customerId = x'OR'1'='1" || b.Vars[1] != "token = <redacted S1>" || !b.VarsAsserted {
		t.Errorf("beat 1 vars %q asserted %v", b.Vars, b.VarsAsserted)
	}
	if b := r.Beats[3]; b.Pin == nil || b.Pin.Letter != "A" {
		t.Errorf("the stop on line 8 does not pin A: %+v", b)
	}
	if b := r.Beats[2]; b.Vars != nil || b.VarsAsserted {
		t.Errorf("a stop without values asserts some: %+v", b)
	}
	for _, want := range []string{"Línea 2: customerId comes from the URL.", "Línea 3.", "Línea 8: It is pasted into the SQL (marca A).", "Línea 9: And run as is."} {
		if !strings.Contains(rep.Description, want) {
			t.Errorf("description %q lacks %q", rep.Description, want)
		}
	}
	raw, _ := json.Marshal(rep)
	if strings.Contains(string(raw)+stderr, specSecret) {
		t.Error("the report leaks the secret")
	}
}

// A trace also walks a terminal's lines and an exchange's, pane by pane:
// the report gives each stop's line and the description says them.
func TestTraceOnTermAndHTTP(t *testing.T) {
	dir := traceDir(t)
	writeSpec(t, dir, "flow.json", obj{"lang": "en", "steps": []any{
		obj{"labels": []any{"Request", "Response"}, "kind": "http", "request": "req.http", "response": "res.http",
			"say": []any{"The client asks.", "The server answers.",
				obj{"text": "The request line.", "line": 1, "pane": "request"},
				obj{"text": "The status line.", "line": 1, "pane": "response", "zoom": true}}},
		obj{"label": "Effect", "kind": "term", "file": "session.txt",
			"say": []any{"The command runs.", obj{"text": "Its first line.", "line": 1, "vars": []any{"rows = 3"}}, obj{"line": 2}}},
	}})
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.gif", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	lines := func(i int) (out []int) {
		for _, b := range rep.Steps[i].Resolve.Beats {
			if b.Line != nil {
				out = append(out, *b.Line)
			}
		}
		return out
	}
	if got := lines(0); len(got) != 2 || got[0] != 1 || got[1] != 1 {
		t.Errorf("http stops %v", got)
	}
	if got := lines(1); len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Errorf("term stops %v", got)
	}
	if b := rep.Steps[1].Resolve.Beats[1]; len(b.Vars) != 1 || b.Vars[0] != "rows = 3" || !b.VarsAsserted {
		t.Errorf("a terminal stop's values: %+v", b)
	}
	for _, want := range []string{"Line 1: The request line.", "Line 1: Its first line."} {
		if !strings.Contains(rep.Description, want) {
			t.Errorf("description %q lacks %q", rep.Description, want)
		}
	}
}

// An image step's "url" sets the PNG in a browser frame: the step is
// larger by the frame, the report says the address is the author's, and an
// address with a space or a redacted value is refused.
func TestImageStepBrowserFrame(t *testing.T) {
	dir := traceDir(t)
	if code, _, stderr := runTaker(t, dir, "term", "session.txt", "-o", "shot.png"); code != 0 {
		t.Fatalf("shot: %s", stderr)
	}
	spec := func(url string) obj {
		return obj{"redact": []any{specSecret}, "steps": []any{obj{"kind": "image", "file": "shot.png", "url": url, "say": "The page."}}}
	}
	plain := obj{"steps": []any{obj{"kind": "image", "file": "shot.png", "say": "The page."}}}
	size := func(s obj) (int, int, Report) {
		writeSpec(t, dir, "img.json", s)
		code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "img.json", "-o", "img.gif", "--json", "--dry-run")
		if code != 0 {
			t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
		}
		rep := decodeReport(t, stdout)
		return rep.Steps[0].Width, rep.Steps[0].Height, rep
	}
	w0, h0, _ := size(plain)
	w1, h1, rep := size(spec("https://app.example.com/admin"))
	if w1 <= w0 || h1 <= h0 || rep.Steps[0].URL != "https://app.example.com/admin" {
		t.Errorf("framed %dx%d of %dx%d, url %q", w1, h1, w0, h0, rep.Steps[0].URL)
	}
	for url, want := range map[string]string{
		"https://app.example.com/a b":              "steps[0].url: holds a space or a control character",
		"https://app.example.com/?k=" + specSecret: "steps[0].url: holds a value that redact or redact_re hides",
	} {
		writeSpec(t, dir, "img.json", spec(url))
		code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "img.json", "-o", "img.gif", "--json")
		if rep := decodeReport(t, stdout); code != exitUsage || rep.Error == nil || !strings.Contains(rep.Error.Message, want) {
			t.Errorf("%q: exit %d, %+v", url, code, rep.Error)
		}
		if strings.Contains(stdout+stderr, specSecret) {
			t.Error("the refusal carries the secret")
		}
	}
}

// taker frame sets a PNG in a browser window: larger by the frame, the
// PNG's redaction count carried over, the address said to be the caller's;
// it refuses an address with a space, a missing --url and its own input as
// the output.
func TestFrameCommand(t *testing.T) {
	dir := traceDir(t)
	if code, _, stderr := runTaker(t, dir, "term", "session.txt", "-o", "shot.png"); code != 0 {
		t.Fatalf("shot: %s", stderr)
	}
	code, stdout, stderr := runTaker(t, dir, "frame", "shot.png", "--url", "https://app.example.com/admin", "-o", "framed.png", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	if rep.Mode != "frame" || rep.Width == 0 || !strings.HasSuffix(rep.Output, "framed.png") {
		t.Errorf("report %+v", rep)
	}
	if !strings.Contains(stdout+stderr, "the address in the bar is the caller's statement") {
		t.Error("the report does not say whose the address is")
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"frame", "shot.png", "--url", "https://a b", "-o", "x.png"}, "--url must be an address"},
		{[]string{"frame", "shot.png", "-o", "x.png"}, "--url"},
		{[]string{"frame", "shot.png", "--url", "https://a.example", "-o", "shot.png"}, "-o names the input"},
		{[]string{"frame", "session.txt", "--url", "https://a.example", "-o", "x.png"}, "is not a PNG"},
	} {
		code, stdout, _ := runTaker(t, dir, append(tc.args, "--json")...)
		if rep := decodeReport(t, stdout); code == 0 || rep.Error == nil || !strings.Contains(rep.Error.Message, tc.want) {
			t.Errorf("%v: exit %d, %+v", tc.args, code, rep.Error)
		}
	}
}
