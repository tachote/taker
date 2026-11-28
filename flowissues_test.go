package main

import (
	"strings"
	"testing"
)

// badSpec has seven independent problems, one of them quoting a secret.
func badSpec() obj {
	return obj{"titel": "IDOR", "speed": 9, "redact": []any{specSecret}, "steps": []any{
		obj{"kind": "terminal", "file": "session.txt"},
		obj{"kind": "http", "request": "req.http", "narration": "Alice asks.", "animate": "spin"},
		obj{"kind": "term", "file": "session.txt", "say": []any{obj{"text": "a", "pin": 0}}, "animate": specSecret},
	}}
}

// One run reports every independent problem of a spec, each with its path
// and the fix for that key, and keeps the spec's secrets out of all of it.
func TestFlowSpecReportsAllIssues(t *testing.T) {
	dir := specDir(t)
	writeSpec(t, dir, "bad.json", badSpec())
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "bad.json", "-o", "x.gif", "--json")
	if code != exitUsage {
		t.Fatalf("exit %d, want %d\n%s%s", code, exitUsage, stdout, stderr)
	}
	if strings.Contains(stdout+stderr, specSecret) {
		t.Error("an issue echoes the spec's secret")
	}
	rep := decodeReport(t, stdout)
	want := []struct{ path, msg, help string }{
		{"titel", `did you mean "title"?`, "this object takes: title,"},
		{"speed", "must be 0.25 to 4, got 9", `"speed": 1`},
		{"steps[0].kind", `did you mean "term"?`, `"kind": "http"`},
		{"steps[1].narration", `did you mean "say"?`, "this object takes: kind,"},
		{"steps[1].animate", `got "spin"`, `"animate": "auto" | "send" | "reveal" | "none"`},
		{"steps[2].say[0].pin", "1 or more, got 0", `"pin": 1`},
		{"steps[2].animate", "got <redacted>", `"animate": "auto" | "type"`},
	}
	if rep.Error == nil || len(rep.Error.Issues) != len(want) {
		t.Fatalf("issues = %+v, want %d", rep.Error, len(want))
	}
	for i, w := range want {
		is := rep.Error.Issues[i]
		if is.Path != w.path || !strings.Contains(is.Message, w.msg) || !strings.Contains(is.Help, w.help) {
			t.Errorf("issue %d = %+v, want %s: ...%s... help ...%s...", i, is, w.path, w.msg, w.help)
		}
	}
	if !strings.HasPrefix(rep.Error.Message, "the spec has 7 problems:") {
		t.Errorf("message = %q", rep.Error.Message)
	}

	// The text output lists them all, each with its help.
	code, _, stderr = runTaker(t, dir, "flow", "--spec", "bad.json", "-o", "x.gif")
	if code != exitUsage {
		t.Fatalf("exit %d", code)
	}
	for _, w := range want {
		if !strings.Contains(stderr, "  - "+w.path+": ") {
			t.Errorf("stderr does not list %s:\n%s", w.path, stderr)
		}
	}
	if strings.Count(stderr, "    help: ") != len(want) {
		t.Errorf("stderr should give one help per issue:\n%s", stderr)
	}
}

// Synonyms a reader reaches for are suggested even when no edit distance
// would find them; a beat's "narration" is its "text".
func TestFlowSpecSynonyms(t *testing.T) {
	dir := specDir(t)
	for _, tc := range []struct {
		spec obj
		path string
		near string
	}{
		{obj{"stpes": []any{}}, "stpes", "steps"},
		{obj{"scenes": []any{}}, "scenes", "steps"},
		{obj{"steps": []any{obj{"type": "term", "file": "session.txt"}}}, "steps[0].type", "kind"},
		{obj{"steps": []any{obj{"kind": "term", "file": "session.txt", "text": "x"}}}, "steps[0].text", "say"},
		{obj{"steps": []any{obj{"kind": "term", "file": "session.txt", "say": []any{obj{"narration": "x"}}}}}, "steps[0].say[0].narration", "text"},
		{obj{"steps": []any{obj{"kind": "http", "request": "req.http", "latency": 12}}}, "steps[0].latency", "elapsed_ms"},
	} {
		writeSpec(t, dir, "s.json", tc.spec)
		code, stdout, _ := runTaker(t, dir, "flow", "--spec", "s.json", "-o", "x.gif", "--json")
		if code != exitUsage {
			t.Errorf("%s: exit %d", tc.path, code)
			continue
		}
		rep := decodeReport(t, stdout)
		found := false
		for _, is := range rep.Error.Issues {
			if is.Path == tc.path && strings.Contains(is.Message, `did you mean "`+tc.near+`"?`) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: issues %+v, want a suggestion of %q", tc.path, rep.Error.Issues, tc.near)
		}
	}
}

// Missing files in different steps are all reported, as input errors.
func TestFlowSpecReportsAllMissingFiles(t *testing.T) {
	dir := specDir(t)
	writeSpec(t, dir, "s.json", obj{"steps": []any{
		obj{"kind": "term", "file": "nope1.txt"},
		obj{"kind": "http", "request": "req.http", "response": "nope2.http"},
	}})
	code, stdout, _ := runTaker(t, dir, "flow", "--spec", "s.json", "-o", "x.gif", "--json")
	if code != exitInput {
		t.Fatalf("exit %d, want %d", code, exitInput)
	}
	rep := decodeReport(t, stdout)
	if len(rep.Error.Issues) != 2 || rep.Error.Issues[0].Path != "steps[0].file" || rep.Error.Issues[1].Path != "steps[1].response" {
		t.Errorf("issues = %+v", rep.Error.Issues)
	}
}
