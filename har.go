package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// A HAR file is what a browser's DevTools or a proxy exports: every
// exchange of a session, as JSON. An http step can take one entry of it
// ("har" plus "entry" or "match") instead of a raw request and response.
// The entry is turned into the text a raw capture file holds — request
// line, headers, body; status line, headers, body — and that text is
// rendered by the same `taker http` pipeline, with the same redaction, as
// a raw file would be. The entry's own time is the measured elapsed_ms
// unless the spec gives one.

// harLog is the part of a HAR file taker reads.
type harLog struct {
	Log struct {
		Entries []harEntry `json:"entries"`
	} `json:"log"`
}

type harEntry struct {
	Time    *float64 `json:"time"`
	Request struct {
		Method      string    `json:"method"`
		URL         string    `json:"url"`
		HTTPVersion string    `json:"httpVersion"`
		Headers     []harPair `json:"headers"`
		PostData    *struct {
			Text     string `json:"text"`
			Encoding string `json:"encoding"`
		} `json:"postData"`
	} `json:"request"`
	Response struct {
		Status      int       `json:"status"`
		StatusText  string    `json:"statusText"`
		HTTPVersion string    `json:"httpVersion"`
		Headers     []harPair `json:"headers"`
		Content     struct {
			Text     string `json:"text"`
			Encoding string `json:"encoding"`
		} `json:"content"`
	} `json:"response"`
}

type harPair struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// harMatch picks an entry by method and a substring of its URL.
type harMatch struct {
	Method, URL string
}

// harMatchKeys are the keys of "match".
var harMatchKeys = []string{"method", "url"}

// parseHARKeys reads "har", "entry" and "match" into st and checks that
// they come together: a HAR with exactly one selector, and no raw capture
// beside it.
func parseHARKeys(g *getter, obj map[string]any, st *specStep) []error {
	at := st.at
	var errs []error
	st.HarEntry = -1
	st.Har = g.str("har")
	_, hasEntry := obj["entry"]
	rawMatch, hasMatch := obj["match"]
	if hasEntry {
		n := g.int("entry")
		if g.err == nil && n < 0 {
			errs = append(errs, usageAt(at+".entry", "must be 0 or more (entries count from 0), got %d", n))
		}
		st.HarEntry = n
	}
	if hasMatch {
		m, ok := rawMatch.(map[string]any)
		if !ok {
			errs = append(errs, usageAt(at+".match", "must be an object such as {\"method\": \"GET\", \"url\": \"/api/invoices/\"}, got %s", jsonKind(rawMatch)))
		} else {
			if err := checkKeys(at+".match", m, harMatchKeys); err != nil {
				errs = append(errs, err)
			}
			sub := &getter{obj: m, at: at + ".match"}
			st.HarMatch = &harMatch{Method: sub.str("method"), URL: sub.str("url")}
			if sub.err != nil {
				errs = append(errs, sub.err)
			} else if st.HarMatch.Method == "" && st.HarMatch.URL == "" {
				errs = append(errs, usageAt(at+".match", "give \"method\", \"url\" (a substring of the entry's URL), or both"))
			}
		}
	}
	switch {
	case st.Har == "" && (hasEntry || hasMatch):
		k := "entry"
		if !hasEntry {
			k = "match"
		}
		errs = append(errs, usageAt(at+"."+k, "selects an entry of a HAR file; give \"har\": \"capture.har\" too"))
	case st.Har != "" && hasEntry && hasMatch:
		errs = append(errs, usageAt(at, "give \"entry\" or \"match\" with \"har\", not both"))
	case st.Har != "" && !hasEntry && !hasMatch:
		errs = append(errs, usageAt(at+".har", "say which exchange to show: \"entry\": N (from 0) or \"match\": {\"method\": \"GET\", \"url\": \"...\"}"))
	}
	if st.Har != "" {
		for _, k := range []string{"request", "response", "file"} {
			if _, ok := obj[k]; ok {
				errs = append(errs, usageAt(at+"."+k, "the step takes its exchange from \"har\"; give \"har\" or \"%s\", not both", k))
			}
		}
	}
	return errs
}

// harMisplaced refuses a .har file given where a raw capture goes: the
// http pipeline would render the JSON as if it were a request.
func harMisplaced(at string, obj map[string]any) error {
	for _, k := range []string{"file", "request", "response"} {
		if s, ok := obj[k].(string); ok && strings.EqualFold(filepath.Ext(s), ".har") {
			return usageAt(at+"."+k, "is a HAR file; give it as \"har\": %q with \"entry\": N or \"match\": {\"method\": \"GET\", \"url\": \"...\"}", s)
		}
	}
	return nil
}

// loadHAR reads the step's HAR, picks its entry and keeps the request and
// response text it renders. The entry's time becomes elapsed_ms when the
// spec gives none and the entry has a response.
func (sp *flowSpec) loadHAR(st *specStep) error {
	path := sp.resolve(st.Har)
	data, err := os.ReadFile(path)
	if err != nil {
		return &specErr{code: exitInput, msg: fmt.Sprintf("%s.har: %v", st.at, err), at: st.at + ".har", text: err.Error()}
	}
	var h harLog
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&h); err != nil {
		var se *json.SyntaxError
		if errors.As(err, &se) {
			line, col := lineCol(data, se.Offset)
			return inputAt(st.at+".har", "%s is not valid JSON (line %d, column %d): %v", st.Har, line, col, se)
		}
		return inputAt(st.at+".har", "%s is not a HAR file: %v", st.Har, err)
	}
	entries := h.Log.Entries
	if len(entries) == 0 {
		return inputAt(st.at+".har", "%s holds no entries (a HAR keeps them in log.entries)", st.Har)
	}
	idx, err := pickHAREntry(st, entries)
	if err != nil {
		return err
	}
	e := entries[idx]
	st.harIndex = idx
	st.harReq = harRequestText(&e)
	st.harRes = harResponseText(&e)
	if st.ElapsedMS < 0 && st.harRes != "" && e.Time != nil && *e.Time >= 0 {
		st.ElapsedMS = int(math.Round(*e.Time))
		st.elapsedFromHAR = true
	}
	return nil
}

// pickHAREntry finds the entry the step names. An index out of range, a
// match that finds none or more than one, lists the entries to pick from.
func pickHAREntry(st *specStep, entries []harEntry) (int, error) {
	if st.HarMatch == nil {
		if st.HarEntry >= len(entries) {
			return 0, &specErr{code: exitUsage, at: st.at + ".entry",
				text: fmt.Sprintf("the HAR holds %d entries (0 to %d), got %d; its entries:\n%s", len(entries), len(entries)-1, st.HarEntry, harListing(entries, nil)),
				help: harEntryHelp}
		}
		return st.HarEntry, nil
	}
	var hits []int
	for i := range entries {
		if harMatches(st.HarMatch, &entries[i]) {
			hits = append(hits, i)
		}
	}
	what := st.HarMatch.describe()
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return 0, &specErr{code: exitUsage, at: st.at + ".match",
			text: fmt.Sprintf("no entry matches %s; the HAR holds:\n%s", what, harListing(entries, nil)),
			help: harEntryHelp}
	}
	return 0, &specErr{code: exitUsage, at: st.at + ".match",
		text: fmt.Sprintf("%d entries match %s; narrow \"url\" or give \"entry\": N instead:\n%s", len(hits), what, harListing(entries, hits)),
		help: fmt.Sprintf("\"entry\": %d", hits[0])}
}

const harEntryHelp = `"har": "capture.har", "entry": 0  or  "match": {"method": "GET", "url": "/api/invoices/"}`

func (m *harMatch) describe() string {
	var parts []string
	if m.Method != "" {
		parts = append(parts, "method "+m.Method)
	}
	if m.URL != "" {
		parts = append(parts, fmt.Sprintf("url containing %q", m.URL))
	}
	return strings.Join(parts, " and ")
}

func harMatches(m *harMatch, e *harEntry) bool {
	if m.Method != "" && !strings.EqualFold(m.Method, e.Request.Method) {
		return false
	}
	return m.URL == "" || strings.Contains(e.Request.URL, m.URL)
}

// harListing is one line per entry — index, method, URL, status — for an
// error that has to say what the HAR holds. only, when set, lists those.
func harListing(entries []harEntry, only []int) string {
	const maxRows, maxURL = 25, 110
	idx := only
	if idx == nil {
		for i := range entries {
			idx = append(idx, i)
		}
	}
	var b strings.Builder
	for n, i := range idx {
		if n == maxRows {
			fmt.Fprintf(&b, "  ... %d more\n", len(idx)-maxRows)
			break
		}
		e := &entries[i]
		u := e.Request.URL
		if r := []rune(u); len(r) > maxURL {
			u = string(r[:maxURL-3]) + "..."
		}
		status := "-"
		if e.Response.Status > 0 {
			status = fmt.Sprint(e.Response.Status)
		}
		fmt.Fprintf(&b, "  [%d] %s %s %s\n", i, e.Request.Method, u, status)
	}
	return strings.TrimRight(b.String(), "\n")
}

// harVersion is a HAR's httpVersion as a start line writes it: "h2" and
// "http/2.0" are HTTP/2, an empty one is HTTP/1.1.
func harVersion(v string) string {
	l := strings.ToLower(strings.TrimSpace(v))
	switch {
	case l == "":
		return "HTTP/1.1"
	case l == "h2" || l == "http/2" || l == "http/2.0":
		return "HTTP/2"
	case l == "h3" || l == "http/3" || l == "http/3.0":
		return "HTTP/3"
	}
	return strings.ToUpper(v)
}

// harRequestText is the entry's request as a raw capture holds it: the
// request line with the origin-form target, the headers in order (HTTP/2
// pseudo-headers folded into the request line and Host), a blank line and
// the body.
func harRequestText(e *harEntry) string {
	target := e.Request.URL
	host := ""
	if u, err := url.Parse(e.Request.URL); err == nil && u.Host != "" {
		target = u.EscapedPath()
		if target == "" {
			target = "/"
		}
		if u.RawQuery != "" {
			target += "?" + u.RawQuery
		}
		host = u.Host
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s\r\n", e.Request.Method, target, harVersion(e.Request.HTTPVersion))
	hasHost := false
	for _, h := range e.Request.Headers {
		if strings.EqualFold(h.Name, "host") {
			hasHost = true
		}
	}
	var lines []string
	for _, h := range e.Request.Headers {
		if strings.HasPrefix(h.Name, ":") {
			if strings.EqualFold(h.Name, ":authority") {
				host = h.Value
			}
			continue
		}
		lines = append(lines, h.Name+": "+h.Value)
	}
	if !hasHost && host != "" {
		lines = append([]string{"Host: " + host}, lines...)
	}
	for _, l := range lines {
		b.WriteString(l + "\r\n")
	}
	b.WriteString("\r\n")
	if pd := e.Request.PostData; pd != nil {
		b.WriteString(harBody(pd.Text, pd.Encoding))
	}
	return b.String()
}

// harResponseText is the entry's response as a raw capture holds it, or
// "" when the entry has none (status 0: blocked, or no answer).
func harResponseText(e *harEntry) string {
	r := &e.Response
	if r.Status <= 0 {
		return ""
	}
	var b strings.Builder
	line := fmt.Sprintf("%s %d", harVersion(r.HTTPVersion), r.Status)
	if t := strings.TrimSpace(r.StatusText); t != "" {
		line += " " + t
	}
	b.WriteString(line + "\r\n")
	for _, h := range r.Headers {
		if strings.HasPrefix(h.Name, ":") {
			continue
		}
		b.WriteString(h.Name + ": " + h.Value + "\r\n")
	}
	b.WriteString("\r\n")
	b.WriteString(harBody(r.Content.Text, r.Content.Encoding))
	return b.String()
}

// harBody decodes a base64 body; one that does not decode stays as given.
func harBody(text, encoding string) string {
	if strings.EqualFold(encoding, "base64") {
		if raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text)); err == nil {
			return string(raw)
		}
	}
	return text
}

// harTempFiles writes the step's request and response text where the http
// pipeline reads them, and returns a cleanup. A response the entry lacks
// is "".
func harTempFiles(st *specStep) (req, res string, cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "taker-har-")
	if err != nil {
		return "", "", func() {}, err
	}
	cleanup = func() { os.RemoveAll(dir) }
	req = filepath.Join(dir, "request.http")
	if err := os.WriteFile(req, []byte(st.harReq), 0o600); err != nil {
		cleanup()
		return "", "", func() {}, err
	}
	if st.harRes != "" {
		res = filepath.Join(dir, "response.http")
		if err := os.WriteFile(res, []byte(st.harRes), 0o600); err != nil {
			cleanup()
			return "", "", func() {}, err
		}
	}
	return req, res, cleanup, nil
}

// harRef names the entry a step shows, for the report's sources: the HAR's
// path and the entry's index.
func harRef(path string, idx int) string { return fmt.Sprintf("%s#entry=%d", path, idx) }

func inputAt(at, format string, args ...any) error {
	text := fmt.Sprintf(format, args...)
	return &specErr{code: exitInput, msg: at + ": " + text, at: at, text: text}
}
