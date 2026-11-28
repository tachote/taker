package main

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tachote/taker/render"
)

const harSecret = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMDQxIn0.abcDEF123"

// testHAR is a small synthetic HAR: a login with a base64 body, an HTTP/2
// exchange with pseudo-headers, and a 403 to the same path prefix.
const testHAR = `{"log":{"version":"1.2","creator":{"name":"test","version":"1"},"entries":[
{"time":211.4,"request":{"method":"POST","url":"https://billing.test.local/api/login","httpVersion":"HTTP/1.1",
 "headers":[{"name":"Host","value":"billing.test.local"},{"name":"Content-Type","value":"application/json"}],
 "postData":{"mimeType":"application/json","text":"{\"email\":\"alice@test.local\"}"}},
 "response":{"status":200,"statusText":"OK","httpVersion":"HTTP/1.1","headers":[{"name":"Content-Type","value":"application/json"}],
 "content":{"mimeType":"application/json","text":"eyJ1c2VyX2lkIjoxMDQxfQ==","encoding":"base64"}}},
{"time":86.6,"request":{"method":"GET","url":"https://billing.test.local/api/invoices/88213?x=1","httpVersion":"h2",
 "headers":[{"name":":authority","value":"billing.test.local"},{"name":":method","value":"GET"},{"name":"authorization","value":"Bearer ` + harSecret + `"}]},
 "response":{"status":200,"statusText":"","httpVersion":"h2","headers":[{"name":"content-type","value":"application/json"}],
 "content":{"text":"{\n  \"owner_id\": 2077\n}"}}},
{"time":90,"request":{"method":"GET","url":"https://billing.test.local/api/invoices/88214","httpVersion":"h2","headers":[]},
 "response":{"status":403,"statusText":"","httpVersion":"h2","headers":[],"content":{}}}
]}}`

func harEntries(t *testing.T) []harEntry {
	t.Helper()
	var h harLog
	if err := json.Unmarshal([]byte(testHAR), &h); err != nil {
		t.Fatal(err)
	}
	return h.Log.Entries
}

// An entry becomes the text a raw capture holds: origin-form target,
// headers in order, pseudo-headers folded into Host, a decoded body.
func TestHARText(t *testing.T) {
	es := harEntries(t)
	for _, tc := range []struct {
		got, want string
	}{
		{harRequestText(&es[0]), "POST /api/login HTTP/1.1\r\nHost: billing.test.local\r\nContent-Type: application/json\r\n\r\n{\"email\":\"alice@test.local\"}"},
		{harResponseText(&es[0]), "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n{\"user_id\":1041}"},
		{harRequestText(&es[1]), "GET /api/invoices/88213?x=1 HTTP/2\r\nHost: billing.test.local\r\nauthorization: Bearer " + harSecret + "\r\n\r\n"},
		{harResponseText(&es[1]), "HTTP/2 200\r\ncontent-type: application/json\r\n\r\n{\n  \"owner_id\": 2077\n}"},
		{harRequestText(&es[2]), "GET /api/invoices/88214 HTTP/2\r\nHost: billing.test.local\r\n\r\n"},
	} {
		if tc.got != tc.want {
			t.Errorf("got  %q\nwant %q", tc.got, tc.want)
		}
	}
}

// harStepFor is specStepFor with the files read first, as runFlowSpec
// reads them: a HAR step's text comes from checkFiles.
func harStepFor(t *testing.T, dir string, spec []byte) *render.StoryStep {
	t.Helper()
	sp, err := parseFlowSpec(spec, dir)
	if err == nil {
		err = sp.checkFiles()
	}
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
		t.Fatalf("step did not build: exit %d %+v", code, rep.rep.Error)
	}
	return ss
}

func harDir(t *testing.T) string {
	t.Helper()
	dir := specDir(t)
	writeFiles(t, dir, map[string]string{"cap.har": testHAR})
	return dir
}

// A HAR step renders exactly what the same exchange as raw files renders,
// takes the entry's time as elapsed_ms, and keeps the spec's redaction.
func TestFlowSpecHARStep(t *testing.T) {
	dir := harDir(t)
	es := harEntries(t)
	writeFiles(t, dir, map[string]string{"h.req": harRequestText(&es[1]), "h.res": harResponseText(&es[1])})
	redact := []any{`eyJ[A-Za-z0-9_.-]+`}
	build := func(step obj) (*specStep, []byte) {
		spec, _ := json.Marshal(obj{"redact_re": redact, "steps": []any{step}})
		sp, err := parseFlowSpec(spec, dir)
		if err == nil {
			err = sp.checkFiles()
		}
		if err != nil {
			t.Fatal(err)
		}
		return &sp.Steps[0], spec
	}
	st, spec := build(obj{"har": "cap.har", "match": obj{"method": "get", "url": "88213"}, "mark": `"owner_id": 2077`})
	if st.Kind != "http" || st.ElapsedMS != 87 || st.harIndex != 1 {
		t.Fatalf("kind %q elapsed %d index %d, want http 87 1", st.Kind, st.ElapsedMS, st.harIndex)
	}
	fromHAR := harStepFor(t, dir, spec)
	_, raw := build(obj{"kind": "http", "request": "h.req", "response": "h.res", "mark": `"owner_id": 2077`, "elapsed_ms": 87})
	fromFiles := harStepFor(t, dir, raw)
	if !samePixels(fromHAR.Final, fromFiles.Final) {
		t.Error("the HAR step does not render what the same raw capture renders")
	}
	if fromHAR.ElapsedMS != 87 || fromHAR.Status != "200" {
		t.Errorf("chip: elapsed %d status %q, want 87 and 200", fromHAR.ElapsedMS, fromHAR.Status)
	}
	st, _ = build(obj{"har": "cap.har", "entry": 0, "elapsed_ms": 300})
	if st.ElapsedMS != 300 {
		t.Errorf("an explicit elapsed_ms became %d", st.ElapsedMS)
	}

	writeSpec(t, dir, "h.json", obj{"redact_re": redact, "steps": []any{
		obj{"labels": []any{"Request", "Response"}, "har": "cap.har", "entry": 1, "say": "Alice asks for invoice 88213."},
	}})
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "h.json", "-o", "h.gif", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	if strings.Contains(stdout+stderr, harSecret) {
		t.Error("the HAR's token reached the report")
	}
	rep := decodeReport(t, stdout)
	if got := rep.Steps[0].Sources; len(got) != 2 || !strings.HasSuffix(got[0].Path, "cap.har#entry=1") {
		t.Errorf("sources = %+v, want the HAR entry", got)
	}
}

// A HAR selector that finds nothing, or too much, lists the entries; a
// HAR where a raw capture goes is sent to the "har" key.
func TestFlowSpecHARRefusals(t *testing.T) {
	dir := harDir(t)
	listing := "[0] POST https://billing.test.local/api/login 200"
	for _, tc := range []struct {
		name string
		step obj
		code int
		want []string
	}{
		{"index past the end", obj{"har": "cap.har", "entry": 7}, exitUsage,
			[]string{"steps[0].entry: the HAR holds 3 entries (0 to 2), got 7", listing, "[2] GET https://billing.test.local/api/invoices/88214 403"}},
		{"no match", obj{"har": "cap.har", "match": obj{"url": "/nope"}}, exitUsage,
			[]string{`steps[0].match: no entry matches url containing "/nope"`, listing}},
		{"ambiguous match", obj{"har": "cap.har", "match": obj{"method": "GET", "url": "/invoices/"}}, exitUsage,
			[]string{"steps[0].match: 2 entries match", "[1] GET", "[2] GET"}},
		{"har as file", obj{"file": "cap.har"}, exitUsage, []string{`steps[0].file: is a HAR file; give it as "har": "cap.har"`}},
		{"har as request", obj{"kind": "http", "request": "cap.har", "response": "res.http"}, exitUsage, []string{`steps[0].request: is a HAR file`}},
		{"no selector", obj{"har": "cap.har"}, exitUsage, []string{`steps[0].har: say which exchange to show`}},
		{"both selectors", obj{"har": "cap.har", "entry": 0, "match": obj{"url": "x"}}, exitUsage, []string{`not both`}},
		{"selector without har", obj{"kind": "http", "request": "req.http", "entry": 1}, exitUsage, []string{`steps[0].entry: selects an entry of a HAR file`}},
		{"har and request", obj{"har": "cap.har", "entry": 0, "request": "req.http"}, exitUsage, []string{`steps[0].request: the step takes its exchange from "har"`}},
		{"bad match key", obj{"har": "cap.har", "match": obj{"path": "x"}}, exitUsage, []string{`steps[0].match.path: unknown key`}},
		{"missing har", obj{"har": "nope.har", "entry": 0}, exitInput, []string{"steps[0].har: "}},
		{"not json", obj{"har": "req.http", "entry": 0}, exitInput, []string{"steps[0].har: req.http is not valid JSON"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeSpec(t, dir, "bad.json", obj{"steps": []any{tc.step}})
			code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "bad.json", "-o", "x.gif", "--json")
			if code != tc.code {
				t.Fatalf("exit %d, want %d\n%s%s", code, tc.code, stdout, stderr)
			}
			rep := decodeReport(t, stdout)
			for _, w := range tc.want {
				if rep.Error == nil || !strings.Contains(rep.Error.Message, w) {
					t.Errorf("error = %+v, want it to contain %q", rep.Error, w)
				}
			}
		})
	}
}

// A HAR's own secrets stay out of an error that lists its entries when the
// spec names them.
func TestFlowSpecHARListingIsScrubbed(t *testing.T) {
	dir := t.TempDir()
	har := strings.Replace(testHAR, "/api/invoices/88214", "/api/invoices/88214?token="+specSecret, 1)
	writeFiles(t, dir, map[string]string{"cap.har": har})
	writeSpec(t, dir, "bad.json", obj{"redact": []any{specSecret}, "steps": []any{obj{"har": "cap.har", "entry": 9}}})
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "bad.json", "-o", "x.gif", "--json")
	if code != exitUsage {
		t.Fatalf("exit %d", code)
	}
	if strings.Contains(stdout+stderr, specSecret) {
		t.Error("the entry listing carries the spec's secret")
	}
	if !strings.Contains(stdout, "token=<redacted>") {
		t.Errorf("the listing should show the masked URL:\n%s", stdout)
	}
}
