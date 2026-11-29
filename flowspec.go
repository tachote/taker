package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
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
	TargetS    float64 // seconds the video should fit in; 0 = not given
	dir        string
	// Intro and Outro are the optional title and recap cards.
	Intro   bool
	Summary string
	Outro   bool
	Verdict string
	// NoProvenance drops the outro's "Generated with taker" footnote.
	NoProvenance bool
	// CapturedAt is when the exchange was captured (UTC), zero when not
	// given: the stamp on every frame and the outro's provenance say it.
	CapturedAt time.Time
	// Demo is "stamp": "demo": the evidence is made up, and every frame
	// says so.
	Demo bool
}

type specStep struct {
	at        string // "steps[2]", for messages
	Kind      string
	Label     string   // the first stage's label
	Labels    []string // one per stage: two for a sent request whose response is its own stage
	Say       []string
	SayAt     []string // the moment each beat starts at; "" plays it in order
	SayFX     []render.BeatFX
	SayPin    []string   // a pin given as a mark's letter, resolved once the marks are known
	SayVars   [][]string // a trace stop's watch values, "name = value", one list per beat
	Taint     []string   // values a trace's watch values show in the marks' colour
	Morph     bool       // snap: walk in from the snap step before, row by row
	SaySpeak  []string   // per beat: what a voice says instead of the text, "" for the text
	URL       string     // image: the address its browser frame shows
	Watch     string     // "panel" (default) or "inline": where a trace's values show
	Impact    []string   // the outro's line for each stage
	labelsKey bool       // the labels came as "labels", not "label"
	sayList   bool       // "say" came as a list: messages index its beats
	Anim      string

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

	// Har, HarEntry and HarMatch take the exchange from a HAR file (see
	// har.go); harReq and harRes are the entry's text, read by checkFiles.
	Har            string
	HarEntry       int // -1: not given
	HarMatch       *harMatch
	harReq, harRes string
	harIndex       int
	elapsedFromHAR bool
}

// specErr is a spec that cannot be used. Code says which: a usage error
// for a wrong spec, an input error for a file it names that is not there.
// At and text are the path and the message apart, and help the fix for
// that key, when the error knows them (see flowissues.go).
type specErr struct {
	code           int
	msg            string
	at, text, help string
}

func (e *specErr) Error() string {
	if e.msg == "" {
		if e.at == "" {
			return e.text
		}
		return e.at + ": " + e.text
	}
	return e.msg
}

func usageAt(at, format string, args ...any) error {
	text := fmt.Sprintf(format, args...)
	msg := text
	if at != "" {
		msg = at + ": " + text
	}
	return &specErr{code: exitUsage, msg: msg, at: at, text: text}
}

var (
	specTopKeys = []string{"title", "theme", "transition", "speed", "lang", "redact", "redact_re",
		"hold", "last_hold", "loop", "steps", "intro", "outro", "provenance", "captured_at", "target_s", "stamp"}
	specIntroKeys  = []string{"summary"}
	specOutroKeys  = []string{"verdict"}
	specCommonKeys = []string{"kind", "label", "labels", "say", "animate", "caption", "mark", "mark_re",
		"max_marks", "redact", "redact_re", "redact_keep", "impact"}
	specKindKeys = map[string][]string{
		"snap":  {"file", "lines", "context", "hl", "lang", "title", "chrome", "shadow", "wrap_width", "first_line", "taint", "watch", "morph"},
		"http":  {"request", "response", "file", "har", "entry", "match", "hr", "hs", "nr", "ns", "context", "wrap_width", "elapsed_ms", "taint", "watch"},
		"term":  {"file", "title", "chrome", "shadow", "wrap_width", "taint", "watch"},
		"image": {"file", "url"},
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
	// Every independent problem is collected (flowissues.go); errs ends
	// the parse only once the checks that need a valid value have run.
	errs := []error{checkKeys("", top, specTopKeys)}
	sp := &flowSpec{dir: dir, Speed: 1}
	g := getter{obj: top}
	sp.Title = g.str("title")
	sp.Theme = g.str("theme")
	sp.Transition = g.str("transition")
	rawLang := g.str("lang")
	sp.Lang = strings.ToLower(rawLang)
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
	var err2 error
	sp.Intro, err2 = g.card("intro", specIntroKeys, map[string]*string{"summary": &sp.Summary})
	errs = append(errs, err2)
	sp.Outro, err2 = g.card("outro", specOutroKeys, map[string]*string{"verdict": &sp.Verdict})
	errs = append(errs, err2)
	if _, ok := top["provenance"]; ok {
		sp.NoProvenance = !g.bool("provenance")
	}
	if _, ok := top["captured_at"]; ok {
		raw := g.str("captured_at")
		if !g.bad["captured_at"] {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil || !strings.HasSuffix(raw, "Z") {
				errs = append(errs, usageAt("captured_at", "must be an RFC 3339 UTC time like \"2026-11-27T14:03:00Z\", got %q", raw))
			} else {
				sp.CapturedAt = t.UTC()
			}
		}
	}
	if _, ok := top["stamp"]; ok {
		raw := g.str("stamp")
		switch {
		case g.bad["stamp"]:
		case raw == "demo":
			sp.Demo = true
			if !sp.CapturedAt.IsZero() {
				errs = append(errs, usageAt("stamp", "\"demo\" says the data is made up, and captured_at says when it was captured; drop one"))
			}
		case raw != "capture":
			errs = append(errs, usageAt("stamp", "must be \"capture\" or \"demo\", got %q", raw))
		}
	}
	if sp.Lang != "" && sp.Lang != "en" && sp.Lang != "es" {
		errs = append(errs, usageAt("lang", "must be \"en\" or \"es\", got %q", rawLang))
	}
	if !g.bad["speed"] && !(sp.Speed >= 0.25 && sp.Speed <= 4) {
		errs = append(errs, usageAt("speed", "must be 0.25 to 4, got %g", sp.Speed))
	}
	if sp.Lang == "" {
		sp.Lang = "en"
	}
	raw, ok := top["steps"]
	list, isList := raw.([]any)
	switch {
	case !ok:
		errs = append(errs, usageAt("spec", "has no \"steps\" list"))
	case !isList:
		errs = append(errs, usageAt("steps", "must be a list of step objects, got %s", jsonKind(raw)))
	case len(list) < 1 || len(list) > render.MaxFlowSteps:
		errs = append(errs, usageAt("steps", "a flow takes 1 to %d steps, got %d", render.MaxFlowSteps, len(list)))
	default:
		// Each step on its own: a problem in one does not hide another's.
		for i, item := range list {
			st, err := parseSpecStep(fmt.Sprintf("steps[%d]", i), item, i)
			errs = append(errs, err)
			sp.Steps = append(sp.Steps, st)
		}
		for i, st := range sp.Steps {
			switch {
			case !st.Morph:
			case i == 0 || sp.Steps[i-1].Kind != "snap":
				errs = append(errs, usageAt(st.at+".morph", "walks in from the snap step before it, and there is none; put it on the second of two snap steps"))
			case sp.Transition != "" && sp.Transition != "fade":
				errs = append(errs, usageAt(st.at+".morph", "plays in a fade between the two steps; drop \"transition\": %q", sp.Transition))
			}
		}
	}
	errs = append(errs, sp.topErgo(&g, top)...)
	if err := joinSpecErrs(append(g.errs, errs...)...); err != nil {
		return nil, err
	}
	// A step without a label takes the stage number it starts at, in the
	// spec's language.
	word := map[string]string{"en": "Step", "es": "Paso"}[sp.Lang]
	stage := 0
	for i := range sp.Steps {
		st := &sp.Steps[i]
		if len(st.Labels) == 0 {
			st.Labels = []string{word + " " + strconv.Itoa(stage+1)}
		}
		st.Label = st.Labels[0]
		stage += len(st.Labels)
	}
	if stage > render.MaxFlowSteps {
		return nil, usageAt("steps", "the band holds at most %d stages, the steps' labels make %d", render.MaxFlowSteps, stage)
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
	if err := harMisplaced(at, obj); err != nil {
		return specStep{at: at}, err
	}
	g := getter{obj: obj, at: at}
	st := specStep{at: at, ElapsedMS: -1, HarEntry: -1}
	rawKind := g.str("kind")
	st.Kind = strings.ToLower(rawKind)
	if g.err != nil {
		return st, g.err
	}
	if slices.Contains(specExecWords, st.Kind) {
		return st, &specErr{code: exitUsage, msg: at + ".kind: " + specNoExec}
	}
	if st.Kind == "" {
		st.Kind = inferKind(obj)
		if st.Kind == "" {
			if err := kindTypo(at, obj); err != nil {
				return st, err
			}
			if _, ok := obj["file"]; ok {
				return st, usageAt(at, "give \"kind\": http, term, snap or image; a combined HTTP capture (Burp \"Save item\") in \"file\" takes \"kind\": \"http\"")
			}
			return st, usageAt(at, "give \"kind\": http, term, snap or image")
		}
	}
	keys, ok := specKindKeys[st.Kind]
	if !ok {
		return st, usageAt(at+".kind", "must be http, term, snap or image, got %q%s", rawKind, kindHint(rawKind))
	}
	allowed := slices.Concat(specCommonKeys, keys)
	if st.Kind == "image" {
		allowed = []string{"kind", "label", "labels", "say", "animate", "file", "url"}
	}
	var errs []error
	if st.Kind == "image" {
		// An image step with redaction keys gets the reason, not just a
		// list of what it takes.
		for _, k := range []string{"redact", "redact_re", "mark", "mark_re", "caption"} {
			if _, bad := obj[k]; bad {
				allowed = append(allowed, k)
				errs = append(errs, usageAt(at+"."+k, "an image step shows the PNG as it is; render it with %s first (taker snap/http/term), or use that kind here", k))
			}
		}
	}
	errs = append(errs, checkKeys(at, obj, allowed))
	_, hasLabel := obj["label"]
	_, hasLabels := obj["labels"]
	if hasLabel && hasLabels {
		errs = append(errs, usageAt(at, "give \"label\" or \"labels\", not both"))
	}
	if hasLabels {
		st.labelsKey = true
		st.Labels = g.strs("labels")
		if len(st.Labels) > 2 {
			errs = append(errs, usageAt(at+".labels", "takes one label per stage, at most 2 (the request and its response), got %d", len(st.Labels)))
		}
	} else if l := g.str("label"); l != "" {
		st.Labels = []string{l}
	}
	for j, l := range st.Labels {
		where := at + ".label"
		if hasLabels {
			where = fmt.Sprintf("%s.labels[%d]", at, j)
		}
		if strings.ContainsFunc(l, func(r rune) bool { return unicode.IsControl(r) || r == render.RedactRune }) {
			errs = append(errs, usageAt(where, "holds a control or private-use character; the band draws one line"))
		}
	}
	st.Impact = g.strs("impact")
	st.Say, st.SayAt, st.SayFX, st.SayPin, st.SayVars = g.says("say")
	st.Taint = g.strs("taint")
	// "speak": what --voice says for a beat when the written words read
	// badly aloud (an identifier, a symbol).
	if list, ok := obj["say"].([]any); ok {
		st.SaySpeak = make([]string, len(list))
		for j, item := range list {
			if t, ok := item.(map[string]any); ok {
				switch v := t["speak"].(type) {
				case string:
					st.SaySpeak[j] = v
				case nil:
				default:
					errs = append(errs, usageAt(fmt.Sprintf("%s.say[%d].speak", at, j), "must be a string, got %s", jsonKind(v)))
				}
			}
		}
	}
	if _, ok := obj["morph"]; ok {
		st.Morph = g.bool("morph")
	}
	if _, ok := obj["watch"]; ok {
		st.Watch = g.str("watch")
		if !g.bad["watch"] && st.Watch != "panel" && st.Watch != "inline" {
			errs = append(errs, usageAt(at+".watch", "must be \"panel\" or \"inline\", got %q", st.Watch))
		}
	}
	_, sayStr := obj["say"].(string)
	st.sayList = len(st.Say) > 0 && !sayStr
	for j, a := range st.SayAt {
		if a != "" && slices.Index(st.SayAt, a) < j {
			errs = append(errs, usageAt(fmt.Sprintf("%s.say[%d].at", at, j), "say[%d] already starts at this moment; one beat per moment", slices.Index(st.SayAt, a)))
		}
	}
	rawAnim := g.str("animate")
	st.Anim = strings.ToLower(rawAnim)
	st.File, st.Request, st.Response = g.str("file"), g.str("request"), g.str("response")
	if st.URL = g.str("url"); strings.ContainsFunc(st.URL, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		errs = append(errs, usageAt(at+".url", "holds a space or a control character; give the address as the browser shows it"))
	}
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
	st.Shadow = true // a window casts a shadow unless the step says otherwise
	if _, ok := obj["shadow"]; ok {
		st.Shadow = g.bool("shadow")
	}
	st.HR, st.HS, st.NR, st.NS = g.str("hr"), g.str("hs"), g.str("nr"), g.str("ns")
	harErrs := parseHARKeys(&g, obj, &st)
	if _, ok := obj["elapsed_ms"]; ok {
		st.ElapsedMS = g.int("elapsed_ms")
		if !g.bad["elapsed_ms"] && st.ElapsedMS < 0 {
			errs = append(errs, usageAt(at+".elapsed_ms", "must be >= 0, got %d", st.ElapsedMS))
		}
	}
	// The checks below read the values above; one whose key failed is
	// skipped rather than reported twice.
	errs = slices.Concat(errs, g.errs, harErrs)
	inputsBad := g.bad["file"] || g.bad["request"] || g.bad["response"] || g.bad["har"] || len(harErrs) > 0
	if st.Anim == "" {
		st.Anim = "auto"
	}
	if !g.bad["animate"] && !slices.Contains(specAnimations[st.Kind], st.Anim) {
		errs = append(errs, usageAt(at+".animate", "a %s step plays %s, got %q", st.Kind,
			strings.Join(specAnimations[st.Kind], ", "), rawAnim))
	}
	if len(st.Labels) == 2 && !inputsBad && !g.bad["animate"] {
		both := st.File != "" || (st.Request != "" && st.Response != "") || st.Har != ""
		if st.Kind != "http" || !both || (st.Anim != "auto" && st.Anim != "send") {
			errs = append(errs, usageAt(at+".labels", "two labels name a sent request and its response: an http step with both panes that plays \"send\""))
		}
	}
	for j, b := range st.Say {
		where := fmt.Sprintf("%s.say[%d]", at, j)
		if len(st.Say) == 1 {
			if _, isStr := obj["say"].(string); isStr {
				where = at + ".say"
			}
		}
		if st.SayAt[j] != "" {
			where = fmt.Sprintf("%s.say[%d]", at, j)
		}
		if strings.TrimSpace(b) == "" && !(j < len(st.SayFX) && st.SayFX[j].Line > 0 && !st.SayFX[j].Callout) {
			// Only a trace stop may be silent: a step over the line.
			errs = append(errs, usageAt(where, "is empty"))
		} else if strings.ContainsFunc(b, func(r rune) bool { return r != '\n' && (unicode.IsControl(r) || r == render.RedactRune) }) {
			errs = append(errs, usageAt(where, "holds a control or private-use character"))
		}
	}
	switch {
	case inputsBad:
	case st.Kind == "http":
		if st.File != "" && (st.Request != "" || st.Response != "") {
			errs = append(errs, usageAt(at, "give \"file\" (a combined capture) or \"request\"/\"response\", not both"))
		} else if st.File == "" && st.Request == "" && st.Response == "" && st.Har == "" {
			errs = append(errs, usageAt(at, "an http step needs \"request\", \"response\", \"file\" or \"har\""))
		} else if st.Anim == "send" && st.File == "" && st.Har == "" && (st.Request == "" || st.Response == "") {
			errs = append(errs, usageAt(at+".animate", "\"send\" needs a request and a response"))
		}
	default:
		if st.File == "" {
			errs = append(errs, usageAt(at, "a %s step needs \"file\"", st.Kind))
		}
	}
	return st, joinSpecErrs(errs...)
}

// inferKind names the kind a step without one can only be.
func inferKind(obj map[string]any) string {
	_, req := obj["request"]
	_, res := obj["response"]
	_, har := obj["har"]
	if req || res || har {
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
	var errs []error
	for _, k := range keys {
		if slices.Contains(allowed, k) {
			continue
		}
		errs = append(errs, unknownKey(at, k, allowed))
	}
	return joinSpecErrs(errs...)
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
	obj  map[string]any
	at   string
	err  error   // the first error
	errs []error // every error
	bad  map[string]bool
}

// add records an error of key k and marks k's root key bad: a later check
// that reads it is skipped.
func (g *getter) add(k string, err error) {
	if err == nil {
		return
	}
	if g.err == nil {
		g.err = err
	}
	g.errs = append(g.errs, flattenSpecErrs(err)...)
	if g.bad == nil {
		g.bad = map[string]bool{}
	}
	if i := strings.IndexAny(k, "[."); i >= 0 {
		k = k[:i]
	}
	g.bad[k] = true
}

func (g *getter) path(k string) string {
	if g.at == "" {
		return k
	}
	return g.at + "." + k
}

func (g *getter) fail(k, format string, args ...any) {
	g.add(k, usageAt(g.path(k), format, args...))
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

// sayAtRe is the moment a beat may name: a phase of the step, or the Nth
// command of a transcript.
var sayAtRe = regexp.MustCompile(`^(request|send|response|reveal|marks|show|hold|cmd:[1-9][0-9]*)$`)

// says takes narration: a string, or a list whose items are strings (played
// in order) or {"text": ..., "at": ...} objects tied to a moment. A beat
// object with "line" is a trace stop; its "vars" are the watch values there.
func (g *getter) says(k string) (texts, ats []string, fxs []render.BeatFX, pins []string, vars [][]string) {
	v, ok := g.obj[k]
	if !ok || v == nil {
		return nil, nil, nil, nil, nil
	}
	if t, ok := v.(string); ok {
		if t == "" {
			g.fail(k, "is empty")
		}
		return []string{t}, []string{""}, []render.BeatFX{{}}, []string{""}, [][]string{nil}
	}
	list, ok := v.([]any)
	if !ok {
		g.fail(k, "must be a string or a list of beats, got %s", jsonKind(v))
		return nil, nil, nil, nil, nil
	}
	for i, e := range list {
		item := fmt.Sprintf("%s[%d]", k, i)
		switch t := e.(type) {
		case string:
			texts, ats, fxs, pins, vars = append(texts, t), append(ats, ""), append(fxs, render.BeatFX{}), append(pins, ""), append(vars, nil)
		case map[string]any:
			if err := checkKeys(g.path(item), t, specSayKeys); err != nil {
				g.add(k, err)
				return nil, nil, nil, nil, nil
			}
			text, _ := t["text"].(string)
			at, isStr := t["at"].(string)
			if _, ok := t["text"].(string); !ok {
				if _, stop := t["line"]; !stop || t["text"] != nil {
					g.fail(item+".text", "must be a string, got %s", jsonKind(t["text"]))
					return nil, nil, nil, nil, nil
				}
			}
			if _, given := t["at"]; given && !isStr {
				g.fail(item+".at", "must be a string, got %s", jsonKind(t["at"]))
				return nil, nil, nil, nil, nil
			}
			if at != "" && !sayAtRe.MatchString(at) {
				g.fail(item+".at", "must be request, send, response, reveal, marks, show, hold or cmd:N (the Nth \"$ \" command)")
				return nil, nil, nil, nil, nil
			}
			before := len(g.errs)
			fx, pin := g.beatFX(item, t)
			vs := g.traceVars(item, t, fx.Line > 0)
			if len(g.errs) > before {
				return nil, nil, nil, nil, nil
			}
			if text == "" && fx.Line == 0 {
				g.fail(item+".text", "is empty; only a trace stop (\"line\") may be silent")
				return nil, nil, nil, nil, nil
			}
			texts, ats, fxs, pins, vars = append(texts, text), append(ats, at), append(fxs, fx), append(pins, pin), append(vars, vs)
		default:
			g.fail(item, "must be a string or {\"text\": ..., \"at\": ...}, got %s", jsonKind(e))
			return nil, nil, nil, nil, nil
		}
	}
	return texts, ats, fxs, pins, vars
}

// traceVars reads a trace stop's "vars": a list of "name = value" strings,
// in the order the watch shows them.
func (g *getter) traceVars(item string, t map[string]any, stop bool) []string {
	v, given := t["vars"]
	if !given || v == nil {
		return nil
	}
	if !stop {
		g.fail(item+".vars", "needs \"line\": watch values belong to a trace stop, the line they hold at")
		return nil
	}
	list, ok := v.([]any)
	if !ok {
		g.fail(item+".vars", "must be a list of \"name = value\" strings, got %s", jsonKind(v))
		return nil
	}
	var out []string
	seen := map[string]int{}
	for j, e := range list {
		at := fmt.Sprintf("%s.vars[%d]", item, j)
		s, ok := e.(string)
		if !ok {
			g.fail(at, "must be a \"name = value\" string, got %s", jsonKind(e))
			return nil
		}
		name, _, found := strings.Cut(s, "=")
		name = strings.TrimSpace(name)
		switch {
		case !found || name == "":
			g.fail(at, "must read \"name = value\": a name, \"=\", then the value")
			return nil
		case strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Co, r) }):
			g.fail(at, "holds a control or private-use character; a watch value is one line")
			return nil
		case seen[name] > 0:
			g.fail(at, "has the name of vars[%d]; a stop shows each value once", seen[name]-1)
			return nil
		}
		seen[name] = j + 1
		out = append(out, s)
	}
	return out
}

// specSayKeys are the keys of a beat object.
var specSayKeys = []string{"text", "at", "pin", "style", "focus", "zoom", "line", "pane", "vars", "speak"}

// beatFX reads how a beat points at the evidence: "pin" (a mark's letter,
// returned to be resolved once the marks are known, or its number in the
// step), "style": "callout" (a bubble beside the mark), "focus" (dim the
// rest) and "zoom" (ease in on the marks).
func (g *getter) beatFX(item string, t map[string]any) (render.BeatFX, string) {
	sub := &getter{obj: t, at: g.path(item)}
	var letter string
	if s, ok := t["pin"].(string); ok {
		if render.MarkIndex(s) < 0 {
			sub.fail("pin", "must be a mark's letter (A, B, ...) or its number in the step, got %q", s)
		}
		letter, t = s, maps.Clone(t)
		delete(t, "pin")
		sub.obj = t
	}
	fx := render.BeatFX{Pin: sub.int("pin"), Focus: sub.bool("focus"), Zoom: sub.bool("zoom"), Line: sub.int("line")}
	if _, given := t["line"]; given && sub.err == nil && fx.Line < 1 {
		sub.fail("line", "must be a source line number, 1 or more, got %d", fx.Line)
	}
	if _, given := t["pane"]; given {
		switch pane := sub.str("pane"); {
		case sub.err != nil:
		case fx.Line == 0:
			sub.fail("pane", "says which pane \"line\" is read in; needs \"line\"")
		case pane == "request":
			fx.Pane = 1
		case pane == "response":
			fx.Pane = 2
		default:
			sub.fail("pane", "must be request or response, got %q", pane)
		}
	}
	switch style := sub.str("style"); style {
	case "", "footer":
	case "callout":
		fx.Callout = true
	default:
		sub.fail("style", "must be footer or callout, got %q", style)
	}
	if _, given := t["pin"]; given && sub.err == nil && fx.Pin < 1 {
		sub.fail("pin", "must be a mark's letter or its number in the step, 1 or more, got %d", fx.Pin)
	}
	for _, e := range sub.errs {
		g.add(item, e)
	}
	return fx, letter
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

// needles is the spec's redaction set: the spec-wide redact and redact_re
// plus every step's own, once each. Every step is rendered with all of
// it: a value one step names as secret is just as secret in the others.
func (sp *flowSpec) needles() (lits, res []string) {
	add := func(out []string, vs []string) []string {
		for _, v := range vs {
			if !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		return out
	}
	lits, res = add(nil, sp.Redact), add(nil, sp.RedactRe)
	for i := range sp.Steps {
		lits, res = add(lits, sp.Steps[i].Redact), add(res, sp.Steps[i].RedactRe)
	}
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
	for _, s := range [][2]string{{"file", st.File}, {"request", st.Request}, {"response", st.Response}, {"har", st.Har}} {
		if s[1] != "" {
			out = append(out, [2]string{s[0], sp.resolve(s[1])})
		}
	}
	return out
}

// checkFiles fails on the first file a step names that cannot be read,
// with the key that names it.
func (sp *flowSpec) checkFiles() error {
	var errs []error
	for i := range sp.Steps {
		st := &sp.Steps[i]
		for _, s := range sp.sources(st) {
			fi, err := os.Stat(s[1])
			if err == nil && fi.IsDir() {
				err = fmt.Errorf("%s is a directory", s[1])
			}
			if err != nil {
				errs = append(errs, &specErr{code: exitInput, msg: fmt.Sprintf("%s.%s: %v", st.at, s[0], err)})
				continue
			}
			if s[0] == "har" {
				errs = append(errs, sp.loadHAR(st))
			}
		}
	}
	return joinSpecErrs(errs...)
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
  "speed": 1,
  "hold": 1.2,
  "last_hold": 3,
  "loop": 0,
  "redact": ["sk_live_4xT9mK2pQrN8vW1"],
  "redact_re": ["eyJ[A-Za-z0-9_-]+\\.[A-Za-z0-9_.-]+"],
  "intro": {"summary": "A leaked client secret is enough to get a token scoped for the admin API."},
  "outro": {"verdict": "Impact: privilege escalation to admin"},
  "steps": [
    {
      "labels": ["Request", "Response"],
      "kind": "http",
      "request": "request.http",
      "response": "response.http",
      "hr": "7",
      "mark": ["\"scope\": \"read:users write:admin\""],
      "redact_keep": 8,
      "animate": "send",
      "elapsed_ms": 143,
      "say": [
        "The web client asks for a token with its own client secret.",
        {"text": "The server answers with a token that carries write:admin.", "at": "marks", "pin": "A", "style": "callout"}
      ],
      "impact": ["The client sends its secret.", "The token carries write:admin unasked."]
    },
    {
      "label": "Code",
      "kind": "snap",
      "file": "oauth/token.py",
      "mark": ["scope = request.form[\"scope\"]"],
      "lines": "10-18",
      "caption": "The granted scope is whatever the client asked for",
      "taint": ["read:users write:admin"],
      "say": [
        "The token endpoint copies the requested scope without checking it.",
        {"text": "The scope comes from the form as it was sent.", "line": 12, "pin": "B",
         "vars": ["scope = read:users write:admin"]},
        {"line": 13},
        {"text": "It goes into the token unchanged.", "line": 16, "zoom": true,
         "vars": ["token.scope = read:users write:admin"]}
      ],
      "impact": "The scope is never checked."
    },
    {
      "label": "Effect",
      "kind": "term",
      "file": "session.txt",
      "mark": ["\"role\": \"admin\""],
      "say": [
        {"text": "With that token, any client lists every admin account.", "at": "cmd:1"},
        {"text": "The first account it returns is an administrator.", "line": 3},
        {"text": "Two of the accounts it returns have the admin role.", "at": "hold", "focus": true, "zoom": true}
      ],
      "impact": "Any client lists the admin accounts."
    }
  ]
}
`

// specHelp is what `taker flow --spec-help` prints: every key a spec takes.
// TestFlowSpecHelpNamesEveryKey keeps it in step with the parser.
const specHelp = `taker flow --spec FILE: the keys a spec takes. Paths start at the spec's directory.

Top level
  key         type              default        what it does
  steps       list of objects   (required)     the steps, in order: 1 to 8 band stages in all
  title       string            none           title at the left of the band (refused if a needle matches it)
  theme       string            vscode-dark    colour theme of the band and of snap/term steps
  transition  string            fade           fade (280 ms), slide (440 ms) or none, between steps
  lang        string            en             en or es: default labels (Step N / Paso N) and the chip's words
  speed       number            1              playback speed, 0.25 to 4
  hold        number            1.2            seconds a step stays settled after its animation and narration
                                               (0.2 to 60)
  last_hold   number            2.5            the same for the last step (0.2 to 120; twice hold when hold
                                               is given)
  loop        integer           0              times the GIF plays; 0 loops forever
  redact      list of strings   none           literals boxed in every rendered step and in all narration
  redact_re   list of strings   none           regular expressions, the same way
  intro       true or object    none           a title card before step 1: the title, a summary and the
                                               stages; needs "title". Object: {"summary": "one or two lines"}
  outro       true or object    none           a recap card after the last step: each stage with its impact
                                               line. Object: {"verdict": "a red chip under the recap"}
  provenance  boolean           true           the outro's muted footnote "Generated with taker <version> ·
                                               <UTC>"; false leaves it out (the file metadata keeps it)
  captured_at string            none           when the exchange was captured, RFC 3339 UTC
                                               ("2026-11-27T14:03:00Z"): the stamp on every frame ("Replay of
                                               a captured exchange · captured 2026-11-27 14:03 UTC") says it
  stamp       string            capture        the line at the foot of every frame and card. capture: "Replay
                                               of a captured exchange" (of "captured evidence" when a step is
                                               code, a terminal or an image). demo: "Demo with made-up data",
                                               for training material; refused with captured_at
  target_s    number            none           seconds one pass should stay under (1 to 600): taker warns
                                               when the video runs longer; it always warns past 45 s

Every step
  kind        string            inferred       http, term, snap or image (http when request/response is given,
                                               image for a .png file; a combined capture in file needs "http")
  label       string            Step N         the step's circle in the band
  labels      list of strings   none           instead of label: two names for a sent request and its response;
                                               the band moves to the second as the request crosses
  say         string or list    none           narration: one beat per moment. A list item is a string or
                                               {"text": "...", "at": MOMENT}
  animate     string            auto           how the step plays (see the kinds below)
  caption     string            none           caption under the image (not on image steps)
  mark        list of strings   none           literals to mark (not on image steps)
  mark_re     list of strings   none           regular expressions to mark
  max_marks   integer           0 (all)        most matches kept per mark literal
  redact      list of strings   none           literals to hide; like the spec's, they apply to every step
  redact_re   list of strings   none           patterns to hide; like the spec's, they apply to every step
  redact_keep integer           0              characters of each redacted value left readable in this
                                               step's image; narration boxes the whole value
  impact      string or list    none           what the stage showed, one line for the outro card; one per
                                               stage on a two-label step (a single line goes with the second)

http
  request     path              none           the raw request
  response    path              none           the raw response
  file        path              none           a combined capture (Burp "Save item") instead of the two
  har         path              none           a HAR file (DevTools, a proxy) instead of the three; give one of:
  entry       integer           none             the entry's index in log.entries, from 0
  match       object            none             {"method": "GET", "url": "a substring of its URL"}; must
                                                 find exactly one entry. The entry's time is elapsed_ms
                                                 unless elapsed_ms is given
  hr, hs      string            none           lines to highlight in the request / response ("7", "3-5")
  nr, ns      string            none           line ranges to keep in the request / response
  context     integer           0              lines of context around marks
  wrap_width  integer           0              wrap long lines at this many columns
  elapsed_ms  integer           none           the MEASURED time of the exchange (from the proxy or the
                                               tool that sent it), added to the status chip ("200 OK ·
                                               143 ms"); left out, the chip shows no time at all
  animate     auto | send | reveal | none      auto sends when both panes are there

term
  file        path              (required)     a saved session; "$ " lines are commands, typed on screen
  title, chrome, shadow, wrap_width            as taker term
  animate     auto | type | reveal | none

snap
  file        path              (required)     the source file
  lines, first_line, context, hl, lang, title, chrome, shadow, wrap_width   as taker snap
  animate     auto | reveal | none
  taint       list of strings   none           values a trace stop's vars draw in the marks' red (the
                                               attacker's input as it flows through the code)
  morph       boolean           false          walk in from the snap step before it by moving the lines the two
                                               share: the ones that went fade out, the new ones fade in. For two
                                               versions of the same code (before and after a fix). The step
                                               then opens with its lines in place. Needs transition "fade"
  watch       panel | inline    panel          where a trace's vars show: a "Variables" panel beside the code
                                               (every value so far, whole, the stop's own lit), or a pill
                                               after each line (shortened to the room the line leaves)

image
  url         string            none           set the PNG in a browser window with this address in its bar
                                               (the PNG's own pixels are not touched; the address is your
                                               statement of where the page was, as a caption is)
  file        path              (required)     a finished PNG, shown as it is: no redact, mark or caption
                                               (render it with --redact first); takes kind, label, labels,
                                               say and animate (auto | none)

Moments (the "at" of a beat)
  request, response         the panes of a two-pane http step, as each comes in
  send                      the request crossing to the server
  reveal                    a step with one pane: snap, term or http with animate "reveal"
  marks                     when the marks pop (the last pane that has marks)
  cmd:N                     a term step: when the Nth "$ " command starts to be typed
  output                    a term step with no "$ " command
  show                      a step that plays no animation
  hold                      the settled moment at the end of the step
  A plain string beat starts at the next moment that opens a step's part and has no beat yet: the
  request, the response, the first command, the reveal. Beats left over follow, each with its own
  pause. A beat is typed, then held 290 ms per word less 0.6 of its typing time, at least 1.2 s.

Beats (a say item as an object)
  text        string            (required)     what the narration says
  at          string            next moment    when it starts (see Moments)
  pin         letter or integer none           a mark to point at: its letter ("B"), or its number in the step
                                               (2 is the step's second mark). Marks are lettered A, B, C, ...
                                               across the whole flow, in reading order, panes left to right;
                                               the letter shows on the mark as a square badge. An hr/hs/hl
                                               highlight of whole lines is context, not a mark: no badge, no pin
  style       string            footer         footer (the narration card, 2 lines) or callout (a bubble beside
                                               the pinned mark, or beside all the marks; 3 lines)
  focus       bool              false          dim everything but the pinned mark (or all the marks) while the
                                               beat plays; a pin, a callout or a zoom dims the same way
  zoom        bool              false          ease in on the pinned mark (or all the marks) and back out; the
                                               image is scaled, never rendered again
  speak       string            the text       what --voice says for the beat, when the written words read
                                               badly aloud: "customer id" for customerId. Scrubbed like the text
  line        integer           none           a trace stop, like a debugger paused on that line: a yellow
                                               pointer (or a bar, in a pane with no room beside it) moves to
                                               it, the line is lit behind the text, and past stops leave a
                                               dot. snap: the source line, as numbered in the file. term: the
                                               transcript's line. http: the line as numbered in its pane (see
                                               "pane"). Must be a line the step shows. text may be "" or left
                                               out: a silent step. Stops play once the step is all shown, in
                                               order; "at" is refused on them
  pane        string            none           http, with line: request or response, the pane the line is
                                               read in; required when the step shows both
  vars        list of strings   none           with line: the values at that stop, "name = value", in the
                                               step's watch panel (or a pill after the line: see "watch"). A
                                               value that changed at this stop is bright and barred, the
                                               others muted
  Card text, impact lines and callouts go through the same redaction as narration; a value that
  redact or redact_re hides is refused on a card, which draws one line and cannot box it.

Never: exec, command, cmd, run, sh or shell. A spec does not run commands.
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

// reportNarration is narration as the report carries it: a box is the
// word, with the name of the value it hides ("<redacted S1>").
func reportNarration(s string) string {
	var b strings.Builder
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case r == render.RedactRune:
			if i+1 < len(rs) && render.TagOf(rs[i+1]) > 0 {
				b.WriteString("<redacted " + render.TagName(render.TagOf(rs[i+1])) + ">")
			} else {
				b.WriteString("<redacted>")
			}
		case render.TagOf(r) > 0:
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// statusLineRe finds the status in a start line: "200 OK" in
// "HTTP/1.1 200 OK".
var statusLineRe = regexp.MustCompile(`^HTTP/[0-9.]+\s+([1-5][0-9][0-9](?:\s+.*)?)$`)

// statusSpan is what an HTTP response's start line says, with the byte
// offset of the status in response.
func statusSpan(response string) (string, int) {
	off := len(response) - len(strings.TrimLeft(response, "\r\n"))
	first, _, _ := strings.Cut(response[off:], "\n")
	line := strings.TrimSpace(first)
	off += strings.Index(first, line)
	m := statusLineRe.FindStringSubmatchIndex(line)
	if m == nil {
		return "", -1
	}
	raw := line[m[2]:m[3]]
	status := strings.TrimSpace(raw)
	return status, off + m[2] + strings.Index(raw, status)
}

// chipStatus is the status the chip may print: none when a redaction
// touches it. The pane boxes what a needle or a pattern matches in the
// whole response, and a pattern can match the start line without matching
// the status alone ("HTTP/1\.1 \d+ \S+"); the chip must not print what the
// pane hides. Every start is tried, so a match the pane's left-to-right
// scan would cut short still counts: the chip errs on the side of saying
// less.
func chipStatus(response string, lits []string, res []*regexp.Regexp) string {
	status, at := statusSpan(response)
	if status == "" || spanHidden(response, at, at+len(status), lits, res) {
		return ""
	}
	return status
}

// spanHidden reports whether a redaction needle or pattern touches
// text[at:end] anywhere it matches in text.
func spanHidden(text string, at, end int, lits []string, res []*regexp.Regexp) bool {
	hit := func(a, b int) bool { return a < end && b > at }
	for _, l := range lits {
		for i := max(0, at-len(l)+1); l != "" && i < end && i+len(l) <= len(text); i++ {
			if strings.HasPrefix(text[i:], l) && hit(i, i+len(l)) {
				return true
			}
		}
	}
	for _, re := range res {
		for i := 0; i < end; i++ {
			if m := re.FindStringIndex(text[i:]); m != nil && hit(i+m[0], i+m[1]) {
				return true
			}
		}
	}
	return false
}

// httpTarget is a request's method and path for the description:
// "POST /oauth2/token". The host, query and fragment are left out: the
// description has 500 characters for the whole flow. It is "" when the
// request line is not one, or when a needle touches it: the description
// never says what the image boxes.
func httpTarget(request string, lits []string, res []*regexp.Regexp) string {
	end := strings.IndexAny(request, "\r\n")
	if end < 0 {
		end = len(request)
	}
	f := strings.Fields(request[:end])
	if len(f) < 2 || strings.ContainsFunc(f[0], func(r rune) bool { return r < 'A' || r > 'Z' }) {
		return ""
	}
	if spanHidden(request, 0, end, lits, res) {
		return ""
	}
	path := f[1]
	if i := strings.Index(path, "://"); i > 0 {
		path = "/"
		if j := strings.IndexByte(f[1][i+3:], '/'); j >= 0 {
			path = f[1][i+3+j:]
		}
	}
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	if path == "" || strings.ContainsFunc(path, unicode.IsControl) {
		return ""
	}
	return f[0] + " " + path
}

// card reads an optional card key: true, false, or an object with the
// given string keys (an object turns the card on).
func (g *getter) card(k string, keys []string, out map[string]*string) (bool, error) {
	v, ok := g.obj[k]
	if !ok || v == nil {
		return false, nil
	}
	switch t := v.(type) {
	case bool:
		return t, nil
	case map[string]any:
		if err := checkKeys(k, t, keys); err != nil {
			return false, err
		}
		sub := &getter{obj: t, at: k}
		for name, dst := range out {
			*dst = sub.str(name)
			if sub.err == nil && strings.ContainsFunc(*dst, func(r rune) bool { return unicode.IsControl(r) || r == render.RedactRune }) {
				sub.fail(name, "holds a control or private-use character; the card draws one line")
			}
		}
		return true, joinSpecErrs(sub.errs...)
	}
	return false, usageAt(k, "must be true, false or an object, got %s", jsonKind(v))
}
