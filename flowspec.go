package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/tachote/taker/render"
)

// A flow spec is the script of a walk-through: which evidence each step
// renders, how it plays, and what the narration says at each moment. An
// agent writes it once and gets the GIF and a report of what every frame
// shows; nothing in it runs a command — a transcript comes in as a file.
//
// Every step is rendered by the same code its own command uses (`taker
// snap`, `taker http`, `taker term`), with the spec's redaction added to the
// step's own, so the PNG a step would write is exactly what its settled
// frame shows.

type flowSpec struct {
	Title      string
	Theme      string
	Transition string
	Speed      float64
	Lang       string
	Hold       float64 // seconds; 0 = not given
	LastHold   float64
	Loop       int
	HasLoop    bool
	Redact     []string
	RedactRe   []string
	Steps      []specStep
	dir        string
}

type specStep struct {
	at    string // "steps[2]", for messages
	Kind  string
	Label string
	Say   []string
	Anim  string

	File, Request, Response string
	Mark, MarkRe            []string
	Redact, RedactRe        []string
	RedactKeep, MaxMarks    int
	Caption                 string

	Lines, HL, Lang, Title, Chrome string
	Context, WrapWidth, FirstLine  int
	Shadow                         bool
	HR, HS, NR, NS                 string
	ElapsedMS                      int // -1: not given
}

// specErr is a spec that cannot be used. Code says which: a usage error
// for a wrong spec, an input error for a file it names that is not there.
type specErr struct {
	code int
	msg  string
}

func (e *specErr) Error() string { return e.msg }

func usageAt(at, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	if at != "" {
		msg = at + ": " + msg
	}
	return &specErr{code: exitUsage, msg: msg}
}

var (
	specTopKeys = []string{"title", "theme", "transition", "speed", "lang", "redact", "redact_re",
		"hold", "last_hold", "loop", "steps"}
	specCommonKeys = []string{"kind", "label", "say", "animate", "caption", "mark", "mark_re",
		"max_marks", "redact", "redact_re", "redact_keep"}
	specKindKeys = map[string][]string{
		"snap":  {"file", "lines", "context", "hl", "lang", "title", "chrome", "shadow", "wrap_width", "first_line"},
		"http":  {"request", "response", "file", "hr", "hs", "nr", "ns", "context", "wrap_width", "elapsed_ms"},
		"term":  {"file", "title", "chrome", "shadow", "wrap_width"},
		"image": {"file"},
	}
	specAnimations = map[string][]string{
		"http":  {"auto", "send", "reveal", "none"},
		"term":  {"auto", "type", "reveal", "none"},
		"snap":  {"auto", "reveal", "none"},
		"image": {"auto", "none"},
	}
	// Keys and kinds that would run something. A script that runs commands
	// would make the GIF's provenance whatever the script did that day.
	specExecWords = []string{"exec", "command", "cmd", "run", "sh", "shell"}
)

const specNoExec = "a flow spec never runs commands; run `taker exec -o x.png -- ...` or save the session " +
	"and use it as a transcript step (\"kind\": \"term\", \"file\": \"session.txt\")"

// parseFlowSpec reads a spec. dir is where relative paths start: the
// spec's own directory, or the working directory for a spec on stdin.
func parseFlowSpec(data []byte, dir string) (*flowSpec, error) {
	root, err := decodeSpecJSON(data)
	if err != nil {
		return nil, err
	}
	top, ok := root.(map[string]any)
	if !ok {
		return nil, usageAt("spec", "must be a JSON object with a \"steps\" list, got %s", jsonKind(root))
	}
	if err := checkKeys("", top, specTopKeys); err != nil {
		return nil, err
	}
	sp := &flowSpec{dir: dir, Speed: 1}
	g := getter{obj: top}
	sp.Title = g.str("title")
	sp.Theme = g.str("theme")
	sp.Transition = g.str("transition")
	sp.Lang = strings.ToLower(g.str("lang"))
	if v, ok := top["speed"]; ok {
		sp.Speed = g.float("speed", v)
	}
	if v, ok := top["hold"]; ok {
		sp.Hold = g.float("hold", v)
	}
	if v, ok := top["last_hold"]; ok {
		sp.LastHold = g.float("last_hold", v)
	}
	if _, ok := top["loop"]; ok {
		sp.Loop, sp.HasLoop = g.int("loop"), true
	}
	sp.Redact = g.strs("redact")
	sp.RedactRe = g.strs("redact_re")
	if g.err != nil {
		return nil, g.err
	}
	if sp.Lang != "" && sp.Lang != "en" && sp.Lang != "es" {
		return nil, usageAt("lang", "must be \"en\" or \"es\", got %q", sp.Lang)
	}
	if !(sp.Speed >= 0.25 && sp.Speed <= 4) {
		return nil, usageAt("speed", "must be 0.25 to 4, got %g", sp.Speed)
	}
	if sp.Lang == "" {
		sp.Lang = "en"
	}
	raw, ok := top["steps"]
	if !ok {
		return nil, usageAt("spec", "has no \"steps\" list")
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, usageAt("steps", "must be a list of step objects, got %s", jsonKind(raw))
	}
	if len(list) < 1 || len(list) > render.MaxFlowSteps {
		return nil, usageAt("steps", "a flow takes 1 to %d steps, got %d", render.MaxFlowSteps, len(list))
	}
	for i, item := range list {
		st, err := parseSpecStep(fmt.Sprintf("steps[%d]", i), item, i)
		if err != nil {
			return nil, err
		}
		sp.Steps = append(sp.Steps, st)
	}
	return sp, nil
}

func parseSpecStep(at string, item any, i int) (specStep, error) {
	obj, ok := item.(map[string]any)
	if !ok {
		return specStep{}, usageAt(at, "must be an object, got %s", jsonKind(item))
	}
	for _, w := range specExecWords {
		if _, ok := obj[w]; ok {
			return specStep{}, &specErr{code: exitUsage, msg: at + "." + w + ": " + specNoExec}
		}
	}
	g := getter{obj: obj, at: at}
	st := specStep{at: at, ElapsedMS: -1}
	st.Kind = strings.ToLower(g.str("kind"))
	if g.err != nil {
		return st, g.err
	}
	if slices.Contains(specExecWords, st.Kind) {
		return st, &specErr{code: exitUsage, msg: at + ".kind: " + specNoExec}
	}
	if st.Kind == "" {
		st.Kind = inferKind(obj)
		if st.Kind == "" {
			return st, usageAt(at, "give \"kind\": http, term, snap or image")
		}
	}
	keys, ok := specKindKeys[st.Kind]
	if !ok {
		return st, usageAt(at+".kind", "must be http, term, snap or image, got %q", st.Kind)
	}
	allowed := slices.Concat(specCommonKeys, keys)
	if st.Kind == "image" {
		allowed = []string{"kind", "label", "say", "animate", "file"}
	}
	if err := checkKeys(at, obj, allowed); err != nil {
		var se *specErr
		// An image step with redaction keys gets the reason, not just a
		// list of what it takes.
		if st.Kind == "image" && errors.As(err, &se) {
			for _, k := range []string{"redact", "redact_re", "mark", "mark_re", "caption"} {
				if _, bad := obj[k]; bad {
					return st, usageAt(at+"."+k, "an image step shows the PNG as it is; render it with %s first (taker snap/http/term), or use that kind here", k)
				}
			}
		}
		return st, err
	}
	st.Label = g.str("label")
	if st.Label == "" {
		st.Label = "Step " + strconv.Itoa(i+1)
	}
	if strings.ContainsFunc(st.Label, unicode.IsControl) {
		return st, usageAt(at+".label", "holds a control character; the band draws one line")
	}
	st.Say = g.strs("say")
	st.Anim = strings.ToLower(g.str("animate"))
	st.File, st.Request, st.Response = g.str("file"), g.str("request"), g.str("response")
	st.Mark, st.MarkRe = g.strs("mark"), g.strs("mark_re")
	st.Redact, st.RedactRe = g.strs("redact"), g.strs("redact_re")
	st.RedactKeep, st.MaxMarks = g.int("redact_keep"), g.int("max_marks")
	st.Caption = g.str("caption")
	st.Lines, st.HL, st.Lang, st.Title, st.Chrome = g.str("lines"), g.str("hl"), g.str("lang"), g.str("title"), g.str("chrome")
	st.Context, st.WrapWidth = g.int("context"), g.int("wrap_width")
	st.FirstLine = 1
	if _, ok := obj["first_line"]; ok {
		st.FirstLine = g.int("first_line")
	}
	st.Shadow = g.bool("shadow")
	st.HR, st.HS, st.NR, st.NS = g.str("hr"), g.str("hs"), g.str("nr"), g.str("ns")
	if _, ok := obj["elapsed_ms"]; ok {
		st.ElapsedMS = g.int("elapsed_ms")
		if g.err == nil && st.ElapsedMS < 0 {
			return st, usageAt(at+".elapsed_ms", "must be >= 0, got %d", st.ElapsedMS)
		}
	}
	if g.err != nil {
		return st, g.err
	}
	if st.Anim == "" {
		st.Anim = "auto"
	}
	if !slices.Contains(specAnimations[st.Kind], st.Anim) {
		return st, usageAt(at+".animate", "a %s step plays %s, got %q", st.Kind,
			strings.Join(specAnimations[st.Kind], ", "), st.Anim)
	}
	for j, b := range st.Say {
		where := fmt.Sprintf("%s.say[%d]", at, j)
		if len(st.Say) == 1 {
			if _, isStr := obj["say"].(string); isStr {
				where = at + ".say"
			}
		}
		if strings.TrimSpace(b) == "" {
			return st, usageAt(where, "is empty")
		}
		if strings.ContainsFunc(b, func(r rune) bool { return r != '\n' && (unicode.IsControl(r) || r == render.RedactRune) }) {
			return st, usageAt(where, "holds a control or private-use character")
		}
	}
	switch st.Kind {
	case "http":
		if st.File != "" && (st.Request != "" || st.Response != "") {
			return st, usageAt(at, "give \"file\" (a combined capture) or \"request\"/\"response\", not both")
		}
		if st.File == "" && st.Request == "" && st.Response == "" {
			return st, usageAt(at, "an http step needs \"request\", \"response\" or \"file\"")
		}
		if st.Anim == "send" && st.File == "" && (st.Request == "" || st.Response == "") {
			return st, usageAt(at+".animate", "\"send\" needs a request and a response")
		}
	default:
		if st.File == "" {
			return st, usageAt(at, "a %s step needs \"file\"", st.Kind)
		}
	}
	return st, nil
}

// inferKind names the kind a step without one can only be.
func inferKind(obj map[string]any) string {
	_, req := obj["request"]
	_, res := obj["response"]
	if req || res {
		return "http"
	}
	if f, ok := obj["file"].(string); ok && strings.EqualFold(filepath.Ext(f), ".png") {
		return "image"
	}
	return ""
}

// decodeSpecJSON parses the spec, saying where a syntax error is in lines
// and columns, which is how an editor finds it.
func decodeSpecJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		var se *json.SyntaxError
		if errors.As(err, &se) {
			line, col := lineCol(data, se.Offset)
			return nil, usageAt("spec", "invalid JSON at line %d, column %d: %v", line, col, se)
		}
		if errors.Is(err, io.EOF) {
			return nil, usageAt("spec", "is empty")
		}
		return nil, usageAt("spec", "invalid JSON: %v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, usageAt("spec", "holds more than one JSON value")
	}
	return v, nil
}

func lineCol(data []byte, off int64) (int, int) {
	off = min(off, int64(len(data)))
	line, col := 1, 1
	for _, b := range data[:off] {
		if b == '\n' {
			line, col = line+1, 1
		} else {
			col++
		}
	}
	return line, col
}

func jsonKind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "a boolean"
	case json.Number:
		return "a number"
	case string:
		return "a string"
	case []any:
		return "a list"
	case map[string]any:
		return "an object"
	}
	return fmt.Sprintf("%T", v)
}

// checkKeys refuses a key the object does not take, naming the closest one
// it does: "reponse" is a typo, and a typo silently ignored is a step that
// renders without its response.
func checkKeys(at string, obj map[string]any, allowed []string) error {
	var keys []string
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if slices.Contains(allowed, k) {
			continue
		}
		where := k
		if at != "" {
			where = at + "." + k
		}
		if near := closest(k, allowed); near != "" {
			return usageAt(where, "unknown key (did you mean %q?)", near)
		}
		return usageAt(where, "unknown key; this object takes %s", strings.Join(allowed, ", "))
	}
	return nil
}

// closest is the allowed key within two edits of k, if any.
func closest(k string, allowed []string) string {
	best, bestD := "", 3
	for _, a := range allowed {
		if d := editDistance(k, a); d < bestD {
			best, bestD = a, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			c := 1
			if ra[i-1] == rb[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

// getter reads typed values out of a JSON object, keeping the first error
// with the key's path.
type getter struct {
	obj map[string]any
	at  string
	err error
}

func (g *getter) path(k string) string {
	if g.at == "" {
		return k
	}
	return g.at + "." + k
}

func (g *getter) fail(k, format string, args ...any) {
	if g.err == nil {
		g.err = usageAt(g.path(k), format, args...)
	}
}

func (g *getter) str(k string) string {
	v, ok := g.obj[k]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		g.fail(k, "must be a string, got %s", jsonKind(v))
	}
	return s
}

// strs takes a string or a list of strings: one mark, or several.
func (g *getter) strs(k string) []string {
	v, ok := g.obj[k]
	if !ok || v == nil {
		return nil
	}
	switch t := v.(type) {
	case string:
		if t == "" {
			g.fail(k, "is empty")
		}
		return []string{t}
	case []any:
		out := make([]string, 0, len(t))
		for i, e := range t {
			s, ok := e.(string)
			if !ok {
				g.fail(fmt.Sprintf("%s[%d]", k, i), "must be a string, got %s", jsonKind(e))
				return nil
			}
			if s == "" {
				g.fail(fmt.Sprintf("%s[%d]", k, i), "is empty")
				return nil
			}
			out = append(out, s)
		}
		return out
	}
	g.fail(k, "must be a string or a list of strings, got %s", jsonKind(v))
	return nil
}

func (g *getter) int(k string) int {
	v, ok := g.obj[k]
	if !ok || v == nil {
		return 0
	}
	n, ok := v.(json.Number)
	if !ok {
		g.fail(k, "must be a whole number, got %s", jsonKind(v))
		return 0
	}
	i, err := strconv.Atoi(n.String())
	if err != nil {
		g.fail(k, "must be a whole number, got %s", n)
	}
	return i
}

func (g *getter) float(k string, v any) float64 {
	n, ok := v.(json.Number)
	if !ok {
		g.fail(k, "must be a number, got %s", jsonKind(v))
		return 0
	}
	f, err := n.Float64()
	if err != nil {
		g.fail(k, "must be a number, got %s", n)
	}
	return f
}

func (g *getter) bool(k string) bool {
	v, ok := g.obj[k]
	if !ok || v == nil {
		return false
	}
	b, ok := v.(bool)
	if !ok {
		g.fail(k, "must be true or false, got %s", jsonKind(v))
	}
	return b
}

// specNeedles collects every redact value in a spec without validating it,
// so the secrets are registered before any message about the spec is
// printed — a malformed spec's error must not carry them either.
func specNeedles(data []byte) (lits, res []string) {
	v, err := decodeSpecJSON(data)
	if err != nil {
		return nil, nil
	}
	var walk func(v any, key string)
	walk = func(v any, key string) {
		switch t := v.(type) {
		case map[string]any:
			for k, e := range t {
				walk(e, k)
			}
		case []any:
			for _, e := range t {
				walk(e, key)
			}
		case string:
			switch key {
			case "redact":
				lits = append(lits, t)
			case "redact_re":
				res = append(res, t)
			}
		}
	}
	walk(v, "")
	return lits, res
}

// resolve makes a spec path absolute from the spec's directory.
func (sp *flowSpec) resolve(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(sp.dir, p)
}

// sources lists a step's input files by role, resolved.
func (sp *flowSpec) sources(st *specStep) [][2]string {
	var out [][2]string
	for _, s := range [][2]string{{"file", st.File}, {"request", st.Request}, {"response", st.Response}} {
		if s[1] != "" {
			out = append(out, [2]string{s[0], sp.resolve(s[1])})
		}
	}
	return out
}

// checkFiles fails on the first file a step names that cannot be read,
// with the key that names it.
func (sp *flowSpec) checkFiles() error {
	for i := range sp.Steps {
		st := &sp.Steps[i]
		for _, s := range sp.sources(st) {
			fi, err := os.Stat(s[1])
			if err == nil && fi.IsDir() {
				err = fmt.Errorf("%s is a directory", s[1])
			}
			if err != nil {
				return &specErr{code: exitInput, msg: fmt.Sprintf("%s.%s: %v", st.at, s[0], err)}
			}
		}
	}
	return nil
}

// withDefaults fills a command struct with its flags' kong defaults, so a
// spec step starts where the command line does.
func withDefaults[T any](v *T) *T {
	rv := reflect.ValueOf(v).Elem()
	rt := rv.Type()
	for i := 0; i < rt.NumField(); i++ {
		def, ok := rt.Field(i).Tag.Lookup("default")
		if !ok {
			continue
		}
		f := rv.Field(i)
		switch f.Kind() {
		case reflect.String:
			f.SetString(def)
		case reflect.Int:
			if n, err := strconv.Atoi(def); err == nil {
				f.SetInt(int64(n))
			}
		case reflect.Float64:
			if n, err := strconv.ParseFloat(def, 64); err == nil {
				f.SetFloat(n)
			}
		case reflect.Bool:
			f.SetBool(def == "true")
		}
	}
	return v
}

// exampleSpec is what `taker flow --example-spec` prints: every common key,
// valid as it stands next to the files it names.
const exampleSpec = `{
  "title": "Token theft → admin API",
  "theme": "vscode-dark",
  "transition": "fade",
  "lang": "en",
  "redact": ["sk_live_4xT9mK2pQrN8vW1"],
  "redact_re": ["eyJ[A-Za-z0-9_-]+\\.[A-Za-z0-9_.-]+"],
  "steps": [
    {
      "label": "Request",
      "kind": "http",
      "request": "request.http",
      "response": "response.http",
      "hr": "7",
      "mark": ["\"scope\": \"read:users write:admin\""],
      "animate": "send",
      "elapsed_ms": 143,
      "say": [
        "The web client asks for a token with its own client secret.",
        "The server answers with a token that carries write:admin."
      ]
    },
    {
      "label": "Code",
      "kind": "snap",
      "file": "oauth/token.py",
      "mark": ["scope = request.form[\"scope\"]"],
      "context": 3,
      "caption": "The granted scope is whatever the client asked for",
      "say": "The token endpoint copies the requested scope without checking it."
    },
    {
      "label": "Effect",
      "kind": "term",
      "file": "session.txt",
      "mark": ["\"role\": \"admin\""],
      "say": "With that token, any client lists every admin account."
    }
  ]
}
`

// specFlagGiven says whether a flag was typed on the command line, so a
// flag overrides the spec only when the analyst asked for it.
func specFlagGiven(argv []string, names ...string) bool {
	for _, a := range argv {
		if a == "--" {
			return false
		}
		for _, n := range names {
			if a == n || strings.HasPrefix(a, n+"=") {
				return true
			}
		}
	}
	return false
}

// narrationScrubber hides every needle of the flow — the spec's, every
// step's, their patterns and the literals' fragments — in narration. The
// union, not the step's own set: a step's beat that names another step's
// secret must not draw it.
func narrationScrubber(rep *reporter) func(string) string {
	return func(s string) string {
		return rep.scrubTo(s, string(render.RedactRune))
	}
}

// reportNarration is narration as the report carries it: a box is the word.
func reportNarration(s string) string {
	return strings.ReplaceAll(s, string(render.RedactRune), "<redacted>")
}

// statusOf is what an HTTP response's start line says: "200 OK" from
// "HTTP/1.1 200 OK".
var statusLineRe = regexp.MustCompile(`^HTTP/[0-9.]+\s+([1-5][0-9][0-9](?:\s+.*)?)$`)

func statusOf(response string) string {
	first, _, _ := strings.Cut(strings.TrimLeft(response, "\r\n"), "\n")
	m := statusLineRe.FindStringSubmatch(strings.TrimSpace(first))
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}
