package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// A spec written by hand, or by an agent, usually has more than one thing
// wrong with it. Reporting them one per run turns a two-minute fix into a
// loop of runs, so the parser collects every problem it can tell apart —
// an unknown key, a wrong type, a missing file in another step — and stops
// early only where a later check depends on an earlier one (no kind, no
// keys to check). Each problem is an issue: its JSON path, what is wrong,
// and the fix for that key — the valid values or a snippet — instead of a
// pointer to the whole example spec.

// SpecIssue is one problem of a spec, in the report's error.issues.
type SpecIssue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
	Help    string `json:"help,omitempty"`
}

// specIssues is several independent problems found in one pass.
type specIssues struct{ errs []error }

func (m *specIssues) Error() string {
	lines := make([]string, len(m.errs))
	for i, e := range m.errs {
		lines[i] = e.Error()
	}
	return strings.Join(lines, "\n")
}

// joinSpecErrs is nil for no error, the error itself for one, and a
// *specIssues for several, nested lists flattened.
func joinSpecErrs(errs ...error) error {
	var flat []error
	for _, e := range errs {
		flat = append(flat, flattenSpecErrs(e)...)
	}
	switch len(flat) {
	case 0:
		return nil
	case 1:
		return flat[0]
	}
	return &specIssues{errs: flat}
}

func flattenSpecErrs(err error) []error {
	if err == nil {
		return nil
	}
	var m *specIssues
	if errors.As(err, &m) {
		var out []error
		for _, e := range m.errs {
			out = append(out, flattenSpecErrs(e)...)
		}
		return out
	}
	return []error{err}
}

// pathPrefixRe splits "steps[0].say[1].at: message" into its path and its
// message, for an error that was built as one string.
var pathPrefixRe = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*(?:\[[0-9]+\])*(?:\.[A-Za-z_][A-Za-z0-9_:]*(?:\[[0-9]+\])*)*): ((?s).*)$`)

// issueOf is one error as an issue, with the help for its key.
func issueOf(err error) (SpecIssue, int) {
	code := exitUsage
	var is SpecIssue
	var se *specErr
	if errors.As(err, &se) {
		code = se.code
		is = SpecIssue{Path: se.at, Message: se.text, Help: se.help}
		if is.Message == "" {
			is.Message = se.msg
			if m := pathPrefixRe.FindStringSubmatch(se.msg); m != nil {
				is.Path, is.Message = m[1], m[2]
			}
		}
	} else {
		is.Message = err.Error()
		if m := pathPrefixRe.FindStringSubmatch(is.Message); m != nil {
			is.Path, is.Message = m[1], m[2]
		}
	}
	if is.Help == "" {
		is.Help = keyHelp(is.Path, is.Message)
	}
	return is, code
}

// failSpec refuses a spec with every issue it holds. The exit code is the
// usage error's when any issue is one; otherwise the first issue's (a
// missing file is an input error). The text output lists each issue with
// its help; the report carries them as error.issues.
func failSpec(rep *reporter, err error) int {
	errs := flattenSpecErrs(err)
	issues := make([]SpecIssue, 0, len(errs))
	code := 0
	for _, e := range errs {
		is, c := issueOf(e)
		issues = append(issues, is)
		if code == 0 || c == exitUsage {
			code = c
		}
	}
	return failIssues(rep, code, issues)
}

// failIssues reports issues already built. Every string goes through the
// reporter's scrub: an issue can quote a value from the spec or an input.
func failIssues(rep *reporter, code int, issues []SpecIssue) int {
	generic := false
	for i := range issues {
		issues[i].Path = rep.scrub(issues[i].Path)
		issues[i].Message = rep.scrub(issues[i].Message)
		issues[i].Help = rep.scrub(issues[i].Help)
		if issues[i].Help == "" {
			generic = true
		}
	}
	if generic && code == exitUsage {
		rep.helpf("taker flow --example-spec prints a complete spec to start from; --spec-help lists every key")
	}
	line := func(is SpecIssue) string {
		if is.Path == "" {
			return is.Message
		}
		return is.Path + ": " + is.Message
	}
	var msg string
	if len(issues) == 1 {
		msg = line(issues[0])
		if issues[0].Help != "" {
			msg += "\n  help: " + issues[0].Help
		}
	} else {
		var b strings.Builder
		fmt.Fprintf(&b, "the spec has %d problems:", len(issues))
		for _, is := range issues {
			b.WriteString("\n  - " + strings.ReplaceAll(line(is), "\n", "\n    "))
			if is.Help != "" {
				b.WriteString("\n    help: " + is.Help)
			}
		}
		msg = b.String()
	}
	kind := map[int]string{exitUsage: kindUsage, exitInput: kindInput, exitRefused: kindRefused}[code]
	if kind == "" {
		kind = kindOutput
	}
	rep.issues = issues
	return rep.fail(code, kind, "%s", msg)
}

// lastKey is the key a path ends in: "steps[0].say[1].at" is "at",
// "steps[0].mark[0]" is "mark", and a step itself ("steps[2]") is "step".
func lastKey(path string) string {
	if path == "" {
		return ""
	}
	if strings.HasSuffix(path, "]") && strings.HasPrefix(path, "steps[") && !strings.Contains(path, ".") {
		return "step"
	}
	k := path[strings.LastIndexByte(path, '.')+1:]
	if i := strings.IndexByte(k, '['); i >= 0 {
		k = k[:i]
	}
	return k
}

// keyHelp is the fix for one key: its valid values, or a snippet of it.
func keyHelp(path, msg string) string {
	key := lastKey(path)
	switch key {
	case "spec":
		if strings.Contains(msg, "JSON") {
			return "fix the JSON at that line and column; taker flow --example-spec prints a valid spec"
		}
		return `{"title": "...", "steps": [{"label": "Request", "kind": "http", "request": "req.http", "response": "res.http", "say": "What it shows."}]}`
	case "steps":
		return `"steps": [{"label": "Request", "kind": "http", "request": "req.http", "response": "res.http", "say": "What it shows."}] (1 to 8 band stages)`
	case "step":
		switch {
		case strings.Contains(msg, "kind"):
			return `"kind": "http" (request/response/file/har), "term" (a transcript file), "snap" (a source file) or "image" (a PNG)`
		case strings.Contains(msg, "http step needs"):
			return `"request": "req.http", "response": "res.http"  or  "file": "capture.http"  or  "har": "capture.har", "entry": 0`
		case strings.Contains(msg, "label"):
			return `"label": "Request"  or, for a sent http step,  "labels": ["Request", "Response"]`
		}
		return `{"label": "Effect", "kind": "term", "file": "session.txt", "say": "What it shows."}`
	case "kind":
		return `"kind": "http" | "term" | "snap" | "image"`
	case "say":
		return `"say": "One beat."  or  ["First beat.", {"text": "Second beat.", "at": "marks", "pin": 1}]; each beat at most 2 lines`
	case "text":
		return `{"text": "What the beat says.", "at": "marks"}`
	case "at":
		return `"at": request | send | response | reveal | marks | show | hold | cmd:N (the Nth "$ " command); one beat per moment`
	case "pin":
		return `"pin": 1 (marks are numbered 1, 2, ... in reading order, panes left to right; an hr/hs/hl highlight counts)`
	case "style":
		return `"style": "footer" | "callout"`
	case "focus", "zoom", "shadow":
		return fmt.Sprintf(`"%s": true | false`, key)
	case "provenance":
		return `"provenance": true | false`
	case "animate":
		for _, k := range []string{"http", "term", "snap", "image"} {
			if strings.Contains(msg, "a "+k+" step") {
				return `"animate": "` + strings.Join(specAnimations[k], `" | "`) + `"`
			}
		}
		return `http: auto | send | reveal | none; term: auto | type | reveal | none; snap: auto | reveal | none; image: auto | none`
	case "label":
		return `"label": "Request" (one line, no control characters, no redacted value)`
	case "labels":
		return `"labels": ["Request", "Response"] (an http step with both panes that plays "send")`
	case "impact":
		return `"impact": "One line for the outro card."  or one per stage on a two-label step: ["The request.", "The response."]`
	case "mark":
		return `"mark": ["\"role\": \"admin\""] (literals, as -m)`
	case "mark_re":
		return `"mark_re": ["Bearer [A-Za-z0-9._-]+"] (Go regular expressions)`
	case "redact":
		return `"redact": ["the literal secret"]`
	case "redact_re":
		return `"redact_re": ["eyJ[A-Za-z0-9_-]+\\.[A-Za-z0-9_.-]+"] (Go regular expressions)`
	case "redact_keep", "max_marks", "context", "wrap_width", "first_line":
		return fmt.Sprintf(`"%s": 3 (a whole number, 0 or more)`, key)
	case "elapsed_ms":
		return `"elapsed_ms": 143 (the time the proxy or HAR recorded for the exchange, never a guess)`
	case "request", "response", "file":
		return `"request": "req.http", "response": "res.http"  or  "file": "capture.http"  or  "har": "capture.har", "entry": 0`
	case "har", "entry", "match", "method", "url":
		return harEntryHelp
	case "hr", "hs", "nr", "ns", "hl":
		return fmt.Sprintf(`"%s": "7" or "3-5"`, key)
	case "lines":
		return `"lines": "10-40"`
	case "chrome":
		return `"chrome": "editor" | "window"`
	case "title":
		return `"title": "IDOR in invoices" (one line, no redacted value)`
	case "theme":
		return `"theme": ` + strings.Join(themeNames(), " | ")
	case "transition":
		return `"transition": "fade" | "slide" | "none"`
	case "speed":
		return `"speed": 1 (0.25 to 4)`
	case "lang":
		return `"lang": "en" | "es"`
	case "hold":
		return `"hold": 1.2 (seconds, 0.2 to 60)`
	case "last_hold":
		return `"last_hold": 2.5 (seconds, 0.2 to 120)`
	case "loop":
		return `"loop": 0 (0 loops forever; up to 65535)`
	case "target_s":
		return `"target_s": 40 (seconds one pass should stay under)`
	case "intro", "summary":
		return `"intro": {"summary": "One or two lines."} (needs "title")`
	case "outro", "verdict":
		return `"outro": {"verdict": "Impact: ..."}`
	case "caption":
		return `"caption": "What the step proves" (one line)`
	}
	return ""
}

// keySynonyms are words for a key that are not within two edits of it.
// The first candidate the object takes is the suggestion: "narration" is
// "say" on a step and "text" in a beat.
var keySynonyms = map[string][]string{
	"narration": {"say", "text"}, "narrate": {"say", "text"}, "narrative": {"say", "text"},
	"text": {"say"}, "speech": {"say", "text"}, "voice": {"say", "text"}, "beats": {"say"},
	"type": {"kind"}, "mode": {"kind"},
	"captured": {"captured_at"}, "captured_on": {"captured_at"}, "timestamp": {"captured_at"},
	"stages": {"steps"}, "scenes": {"steps"}, "slides": {"steps"}, "frames": {"steps"},
	"stpes": {"steps"}, "setps": {"steps"}, "stesp": {"steps"}, "Steps": {"steps"}, "STEPS": {"steps"},
	"elapsed": {"elapsed_ms"}, "time_ms": {"elapsed_ms"}, "latency": {"elapsed_ms"}, "latency_ms": {"elapsed_ms"},
	"duration_ms": {"elapsed_ms"},
	"secrets":     {"redact"}, "mask": {"redact"}, "hide": {"redact"},
	"highlight": {"mark"}, "marks": {"mark"},
	"name": {"label"}, "names": {"labels"},
	"req": {"request"}, "res": {"response"}, "resp": {"response"},
}

// synonymFor is the key k most likely means, among the ones allowed.
func synonymFor(k string, allowed []string) string {
	for _, c := range keySynonyms[k] {
		if slices.Contains(allowed, c) {
			return c
		}
	}
	if c := strings.ToLower(k); c != k && slices.Contains(allowed, c) {
		return c
	}
	return ""
}

// kindSynonyms are the words people use for a step's kind.
var kindSynonyms = map[string]string{
	"terminal": "term", "console": "term", "transcript": "term", "session": "term", "cli": "term",
	"code": "snap", "source": "snap", "src": "snap", "snippet": "snap",
	"png": "image", "img": "image", "screenshot": "image", "picture": "image", "shot": "image",
	"request": "http", "response": "http", "capture": "http", "burp": "http", "har": "http", "https": "http",
}

// kindHint is " (did you mean "term"?)" for a kind word taker knows, or "".
func kindHint(kind string) string {
	if k, ok := kindSynonyms[strings.ToLower(kind)]; ok {
		return fmt.Sprintf(" (did you mean %q?)", k)
	}
	if near := closest(strings.ToLower(kind), []string{"http", "term", "snap", "image"}); near != "" {
		return fmt.Sprintf(" (did you mean %q?)", near)
	}
	return ""
}

// unknownKey is the issue of key k, which the object at "at" does not
// take: a synonym it takes first ("narration" is "say"), then a key within
// two edits, and the keys it takes as the help.
func unknownKey(at, k string, allowed []string) error {
	where := k
	if at != "" {
		where = at + "." + k
	}
	text := "unknown key"
	if near := synonymFor(k, allowed); near != "" {
		text = fmt.Sprintf("unknown key (did you mean %q?)", near)
	} else if near := closest(k, allowed); near != "" {
		text = fmt.Sprintf("unknown key (did you mean %q?)", near)
	}
	return &specErr{code: exitUsage, msg: where + ": " + text, at: where, text: text,
		help: "this object takes: " + strings.Join(allowed, ", ")}
}

// kindTypo is the issue of a step that gives its kind under another key
// ("type", "Kind", "knid"), or nil.
func kindTypo(at string, obj map[string]any) error {
	for k := range obj {
		if synonymFor(k, []string{"kind"}) == "kind" || closest(k, []string{"kind"}) == "kind" {
			text := `unknown key (did you mean "kind"?)`
			return &specErr{code: exitUsage, msg: at + "." + k + ": " + text, at: at + "." + k, text: text,
				help: keyHelp(at+".kind", "")}
		}
	}
	return nil
}
