package main

import (
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/tachote/taker/render"
)

// flowOpts is how a story plays, from the spec with the flags typed on the
// command line on top.
type flowOpts struct {
	theme      *render.Theme
	themeName  string
	transition render.Transition
	holdMS     int
	lastHoldMS int
	loop       int
	speed      float64
	title      string
	lang       string
	// intro and outro are the spec's cards, nil when it asks for none.
	intro, outro *render.StoryCard
	impactAt     []string // each stage's impact key, for messages
	// stamp is the muted line on every frame of a spec's story: a replay,
	// and when it was captured.
	stamp   string
	targetS float64 // the spec's target_s, 0 for none
}

// Narration-era defaults: a step's own animation and beats take the time;
// the hold is the still moment after them.
const (
	storyHold     = 0.5
	storyLastHold = 2.5
	// Past a minute a GIF is a video nobody watches to the end.
	storyWarnMS = 60_000
)

// storyOptions resolves and checks the options. sp is nil in PNG mode.
func storyOptions(cmd *FlowCmd, rep *reporter, sp *flowSpec, argv []string) (*flowOpts, int) {
	o := &flowOpts{themeName: cmd.Theme, speed: cmd.Speed, title: cmd.Title, lang: "en", loop: cmd.Loop}
	trName := cmd.Transition
	hold, lastHold := cmd.Hold, cmd.LastHold
	holdGiven := sp == nil || specFlagGiven(argv, "--hold")
	if sp != nil {
		o.lang, o.targetS = sp.Lang, sp.TargetS
		if sp.Theme != "" && !specFlagGiven(argv, "-T", "--theme") {
			o.themeName = sp.Theme
		}
		if sp.Transition != "" && !specFlagGiven(argv, "--transition") {
			trName = sp.Transition
		}
		if !specFlagGiven(argv, "--speed") {
			o.speed = sp.Speed
		}
		if sp.Title != "" && !specFlagGiven(argv, "--title") {
			o.title = sp.Title
		}
		if sp.HasLoop && !specFlagGiven(argv, "--loop") {
			o.loop = sp.Loop
		}
		if !holdGiven {
			hold = storyHold
			if sp.Hold > 0 {
				hold, holdGiven = sp.Hold, true
			}
		}
		if !specFlagGiven(argv, "--last-hold") {
			lastHold = sp.LastHold
			if lastHold == 0 && !holdGiven {
				lastHold = storyLastHold
			}
		}
	}
	// An error names where the value came from: the spec's key, or the
	// flag that overrode it.
	from := func(key string, flags ...string) string {
		if sp == nil || specFlagGiven(argv, flags...) {
			return flags[len(flags)-1]
		}
		return key
	}
	if strings.ContainsFunc(o.title, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return nil, rep.fail(exitUsage, kindUsage, "%s: holds a control character; the band draws one line", from("title", "--title"))
	}
	o.transition = render.Transition(strings.ToLower(trName))
	if o.transition != render.TransitionFade && o.transition != render.TransitionSlide && o.transition != render.TransitionNone {
		return nil, rep.fail(exitUsage, kindUsage, "%s: must be fade, slide or none, got %q", from("transition", "--transition"), trName)
	}
	if !(hold >= flowMinHold && hold <= flowMaxHold) {
		return nil, rep.fail(exitUsage, kindUsage, "%s: must be %g to %g seconds, got %g", from("hold", "--hold"), flowMinHold, flowMaxHold, hold)
	}
	if lastHold == 0 {
		lastHold = 2 * hold
	} else if !(lastHold >= flowMinHold && lastHold <= 2*flowMaxHold) {
		return nil, rep.fail(exitUsage, kindUsage, "%s: must be %g to %g seconds, got %g", from("last_hold", "--last-hold"), flowMinHold, 2*flowMaxHold, lastHold)
	}
	if o.loop < 0 || o.loop > flowMaxLoop {
		return nil, rep.fail(exitUsage, kindUsage, "%s: must be 0 (forever) to %d, got %d", from("loop", "--loop"), flowMaxLoop, o.loop)
	}
	if !(o.speed >= 0.25 && o.speed <= 4) {
		return nil, rep.fail(exitUsage, kindUsage, "%s: must be 0.25 to 4, got %g", from("speed", "--speed"), o.speed)
	}
	theme, ok := render.Themes[strings.ToLower(o.themeName)]
	if !ok {
		themeHelp(rep)
		return nil, rep.fail(exitUsage, kindUsage, "%s: unknown %q (valid: %s)", from("theme", "-T", "--theme"), o.themeName, strings.Join(themeNames(), ", "))
	}
	o.theme = theme
	o.holdMS = int(math.Round(hold * 1000))
	o.lastHoldMS = int(math.Round(lastHold * 1000))
	return o, 0
}

// themeNames is every theme name, sorted.
func themeNames() []string {
	var names []string
	for n := range render.Themes {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// readSpec reads a spec file, or stdin for "-". Relative paths in it start
// at the directory it is in.
func readSpec(path string) ([]byte, string, error) {
	if path == "-" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return nil, "", fmt.Errorf("read spec from stdin: %w", err)
		}
		wd, err := os.Getwd()
		return data, wd, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	return data, filepath.Dir(path), nil
}

// runFlowSpec renders every step of a spec and plays them as one story.
func runFlowSpec(cmd *FlowCmd, rep *reporter, argv []string) int {
	data, dir, err := readSpec(cmd.Spec)
	if err != nil {
		return rep.fail(exitInput, kindInput, "--spec: %v", err)
	}
	// The needles first: from here on no message carries them, the spec's
	// own errors included.
	// Each literal also as the images match it, normalized: a needle typed
	// with a ZWSP or a decomposed accent hides the plain value too.
	lits, pats := specNeedles(data)
	for _, l := range lits {
		if n := normalizeNeedle(l); n != l && n != "" {
			lits = append(lits, n)
		}
	}
	rep.setSecretsAll(slices.Concat(lits, pats), lits)
	var res []*regexp.Regexp
	for _, p := range pats {
		if re, err := regexp.Compile(p); err == nil {
			res = append(res, re)
		}
	}
	rep.secretRes = res
	rep.scrubSecrets()
	if !outputGiven(argv) {
		cmd.Output = defaultSpecOutput(cmd.Spec, rep)
	}
	// What the band draws goes through the images' own normalization
	// before it is matched: a ZWSP or a soft hyphen inside a secret no
	// longer splits it, and an accent matches however it was typed.
	norm := narrationNormalizer(lits, res)

	sp, err := parseFlowSpec(data, dir)
	if err == nil {
		err = sp.checkFiles()
	}
	if err != nil {
		return failSpec(rep, err)
	}
	if code := flowOutputOK(cmd, rep, sp); code != 0 {
		return code
	}
	opts, code := storyOptions(cmd, rep, sp, argv)
	if opts == nil {
		return code
	}
	// The title and the labels are drawn as typed, in the band, where no
	// box can go: one that holds a needle is refused, and its value is not
	// echoed.
	hides := func(s string) bool { return rep.scrubTo(s, "\x00") != s }
	opts.title = norm(opts.title)
	if hides(opts.title) {
		at := "title"
		if specFlagGiven(argv, "--title") {
			at = "--title"
		}
		return rep.fail(exitUsage, kindUsage, "%s: holds a value that redact or redact_re hides; the band cannot box it, so reword it", at)
	}
	for i := range sp.Steps {
		st := &sp.Steps[i]
		for j := range st.Labels {
			st.Labels[j] = norm(st.Labels[j])
			if hides(st.Labels[j]) {
				at := st.at + ".label"
				if st.labelsKey {
					at = fmt.Sprintf("%s.labels[%d]", st.at, j)
				}
				return rep.fail(exitUsage, kindUsage, "%s: holds a value that redact or redact_re hides; the band cannot box it, so reword it", at)
			}
		}
		st.Label = st.Labels[0]
		// A value split over beats or lines is in no one piece the scrub
		// boxes, yet the viewer reads it whole: refuse it, unechoed.
		split := func(key string, pieces ...string) int {
			if !rep.splitSecret(norm, pieces...) {
				return 0
			}
			return rep.fail(exitUsage, kindUsage, "%s.%s: a value that redact or redact_re hides is split across beats or lines; no box can hide it, so reword it", st.at, key)
		}
		// A watch value is read beside the words and beside its name: check
		// the values right after the beats, then each name with its value.
		pieces := slices.Clone(st.Say)
		var pairs []string
		for _, vs := range st.SayVars {
			for _, v := range vs {
				name, value, _ := strings.Cut(v, "=")
				pieces = append(pieces, strings.TrimSpace(value))
				pairs = append(pairs, strings.TrimSpace(name), strings.TrimSpace(value))
			}
		}
		pieces = append(pieces, pairs...)
		for _, sp := range st.SaySpeak {
			if sp != "" {
				pieces = append(pieces, sp)
			}
		}
		if code := split("say", pieces...); code != 0 {
			return code
		}
		// A watch value's name is drawn as typed, never boxed.
		for j, vs := range st.SayVars {
			for k, v := range vs {
				name, _, _ := strings.Cut(v, "=")
				if hides(norm(name)) {
					return rep.fail(exitUsage, kindUsage, "%s.say[%d].vars[%d]: the name holds a value that redact or redact_re hides; only the value can be boxed, so rename it", st.at, j, k)
				}
			}
		}
		if code := split("caption", st.Caption); code != 0 {
			return code
		}
		if code := split("title", st.Title); code != 0 {
			return code
		}
		st.Caption, st.Title = norm(st.Caption), norm(st.Title)
	}
	if code := specCards(sp, opts, rep, norm, hides); code != 0 {
		return code
	}
	// The spec is hashed with its needles masked, like every input: the
	// raw hash would let anyone holding the GIF test guesses at them.
	rep.addInput("spec", data)

	// A needle of the spec applies to every step; that one step does not
	// hold it is no news. It is news if no step does.
	allLits, allRes := sp.needles()
	misses := map[string]int{}
	drop := func(msg string) bool {
		for _, g := range allLits {
			if msg == fmt.Sprintf("--redact %q matched nothing", g) {
				misses["lit:"+g]++
				return true
			}
		}
		for _, g := range allRes {
			if msg == fmt.Sprintf("--redact-re %q matched nothing", g) {
				misses["re:"+g]++
				return true
			}
		}
		return false
	}
	steps := make([]render.StoryStep, len(sp.Steps))
	reports := make([]FlowStep, len(sp.Steps))
	rendered, total := 0, 0
	letters := 0 // marks lettered by the steps before this one
	var tags redactTags
	seen := map[string]bool{}
	for i := range sp.Steps {
		st := &sp.Steps[i]
		ss, fs, code := buildSpecStep(sp, st, i, opts, cmd.Output, rep, drop, seen)
		if ss == nil {
			return code
		}
		// The boxes first, then the beats: a value is named where the
		// step first shows it.
		ss.Tags = tags.tagBoxes(fs.boxGeo, fs.boxVals)
		for _, b := range st.Say {
			ss.Beats = append(ss.Beats, tags.beat(rep, norm(b)))
		}
		ss.BeatAt = st.SayAt
		ss.BeatFX = slices.Clone(st.SayFX)
		if err := checkBeatFX(st, ss, letters); err != nil {
			return rep.fail(exitUsage, kindUsage, "%s", err)
		}
		if err := checkTrace(st, ss); err != nil {
			return rep.fail(exitUsage, kindUsage, "%s", err)
		}
		ss.WatchInline = st.Watch == "inline"
		ss.Morph = st.Morph
		if st.Kind != "snap" {
			// An exchange or a terminal has values, not variables.
			ss.WatchTitle = "Values"
			if ss.Lang == "es" {
				ss.WatchTitle = "Valores"
			}
		}
		ss.BeatVars = traceVars(st, func(v string) string { return tags.beat(rep, norm(v)) })
		if ss.Geo != nil {
			letters += len(ss.Geo.Pinnable())
		}
		for j, b := range ss.Beats {
			fs.Narration = append(fs.Narration, reportNarration(b))
			spoken := ""
			if j < len(st.SaySpeak) && st.SaySpeak[j] != "" {
				// Scrubbed like the words it stands for.
				spoken = reportNarration(tags.beat(rep, norm(st.SaySpeak[j])))
			}
			fs.spoken = append(fs.spoken, spoken)
		}
		if st.Kind != "image" {
			rendered++
		}
		if fs.Redactions != nil {
			total += *fs.Redactions
		}
		steps[i], reports[i] = *ss, fs
	}
	for _, g := range allLits {
		if rendered > 0 && misses["lit:"+g] == rendered {
			rep.warn("redact %q matched nothing in any step", g)
		}
	}
	for _, g := range allRes {
		if rendered > 0 && misses["re:"+g] == rendered {
			rep.warn("redact_re %q matched nothing in any step", g)
		}
	}
	rep.rep.Redactions = total
	linkValues(rep, steps, reports)
	return playStory(cmd, rep, opts, steps, reports, func(i, j int) string {
		at := sp.Steps[i].at + ".say"
		if sp.Steps[i].sayList {
			at += "[" + strconv.Itoa(j) + "]"
		}
		return at
	})
}

// narrationNormalizer is normalizeInput for text taker draws itself: ANSI
// codes stripped, invisible and format characters deleted, accents composed
// unless that would split a needle. It warns about nothing: the text is
// the spec's own, not evidence.
func narrationNormalizer(lits []string, res []*regexp.Regexp) func(string) string {
	g := newNeedleGuard(8, lits, res)
	return func(s string) string {
		b, _ := stripANSI([]byte(s))
		out, _ := normalizeZeroWidth(b, g)
		return string(out)
	}
}

// flowOutputOK checks -o — a GIF or a WebM, and none of the inputs — and
// the video and key frame flags. sp is nil in PNG mode.
func flowOutputOK(cmd *FlowCmd, rep *reporter, sp *flowSpec) int {
	ext := filepath.Ext(cmd.Output)
	if !strings.EqualFold(ext, ".gif") && !isVideo(cmd.Output) {
		stem := strings.TrimSuffix(cmd.Output, ext)
		rep.helpf("taker flow ... -o %s", stem+".gif")
		rep.helpf("taker flow ... -o %s", stem+".webm")
		rep.helpf("taker flow ... -o %s", stem+".mp4")
		return rep.fail(exitUsage, kindUsage, "-o must end in .gif, .webm or .mp4, got %q", cmd.Output)
	}
	if isMP4(cmd.Output) && cmd.Lossless {
		return rep.fail(exitUsage, kindUsage, "--webm-lossless applies to a .webm; an .mp4 is H.264 in yuv420p, which every player takes")
	}
	if cmd.Voice != "" {
		if !isVideo(cmd.Output) {
			return rep.fail(exitUsage, kindUsage, "--voice needs sound; give -o a .webm or .mp4")
		}
		if sp == nil {
			return rep.fail(exitUsage, kindUsage, "--voice reads a spec's narration; give --spec")
		}
	}
	if cmd.HTML != "" {
		if !strings.EqualFold(filepath.Ext(cmd.HTML), ".html") {
			return rep.fail(exitUsage, kindUsage, "--html must end in .html, got %q", cmd.HTML)
		}
		if !isVideo(cmd.Output) {
			rep.helpf("taker flow ... -o %s --html %s", strings.TrimSuffix(cmd.Output, filepath.Ext(cmd.Output))+".webm", cmd.HTML)
			return rep.fail(exitUsage, kindUsage, "--html plays a video; give -o a .webm or .mp4")
		}
	}
	if cmd.Storyboard != "" && !strings.EqualFold(filepath.Ext(cmd.Storyboard), ".png") {
		return rep.fail(exitUsage, kindUsage, "--storyboard must end in .png, got %q", cmd.Storyboard)
	}
	if cmd.Subtitles != "" {
		if err := subsPathOK(cmd.Subtitles); err != nil {
			return rep.fail(exitUsage, kindUsage, "%v", err)
		}
		if sp == nil {
			return rep.fail(exitUsage, kindUsage, "--subtitles captions a spec's narration; give --spec")
		}
	}
	if !(cmd.Scale >= 0.25 && cmd.Scale <= 1) {
		return rep.fail(exitUsage, kindUsage, "--scale must be 0.25 to 1, got %g", cmd.Scale)
	}
	if cmd.FPS < flowMinFPS || cmd.FPS > flowMaxFPS {
		return rep.fail(exitUsage, kindUsage, "--fps must be %d to %d, got %d", flowMinFPS, flowMaxFPS, cmd.FPS)
	}
	if !isVideo(cmd.Output) && (cmd.Lossless || cmd.FPS != 30) {
		rep.warn("--fps and --webm-lossless apply to a video output; the GIF ignores them")
	}
	var ins []string
	if sp == nil {
		ins = append(ins, cmd.Images...)
	}
	if sp != nil {
		for i := range sp.Steps {
			for _, s := range sp.sources(&sp.Steps[i]) {
				ins = append(ins, s[1])
			}
		}
		if cmd.Spec != "-" {
			ins = append(ins, cmd.Spec)
		}
	}
	for _, in := range ins {
		if samePath(cmd.Output, in) {
			return rep.fail(exitUsage, kindUsage, "-o must differ from the input file — it would overwrite the source")
		}
		if cmd.Keyframes != "" && samePath(filepath.Dir(in), cmd.Keyframes) && strings.EqualFold(filepath.Ext(in), ".png") &&
			slices.ContainsFunc([]string{"step", "paso", "intro", "outro"}, func(p string) bool { return strings.HasPrefix(strings.ToLower(filepath.Base(in)), p) }) {
			return rep.fail(exitUsage, kindUsage, "--keyframes %s holds the input %s; key frames named step*.png, paso*.png, intro.png or outro.png could overwrite it", cmd.Keyframes, in)
		}
	}
	return 0
}

// buildSpecStep renders one step the way its own command would, plus the
// two layers the story plays it from. The step's messages come back
// prefixed with where the step is in the spec.
func buildSpecStep(sp *flowSpec, st *specStep, i int, o *flowOpts, out string, rep *reporter,
	drop func(string) bool, seen map[string]bool) (*render.StoryStep, FlowStep, int) {
	sub := newReporter("", st.Kind)
	sub.quiet = true
	sub.drop = drop
	// The whole spec's needles, not the step's: see needles.
	redact, redactRe := sp.needles()
	ss := &render.StoryStep{Label: st.Label, ElapsedMS: st.ElapsedMS, Lang: o.lang}
	fs := FlowStep{Label: st.Label, Kind: st.Kind}
	if len(st.Labels) > 1 {
		ss.Labels, fs.Labels = st.Labels, st.Labels
	}
	paths := map[string]string{}
	fail := func() (*render.StoryStep, FlowStep, int) {
		forwardWarnings(rep, sub, st.at, seen)
		for _, h := range sub.rep.Help {
			rep.helpf("%s", h)
		}
		if e := sub.rep.Error; e != nil {
			return nil, fs, rep.fail(sub.rep.Exit, e.Kind, "%s: %s", st.at, e.Message)
		}
		return nil, fs, rep.fail(exitFail, kindOutput, "%s: could not render", st.at)
	}
	variant := func(v render.Variant, r func(render.Variant) (*image.NRGBA, error)) *image.NRGBA {
		img, err := r(v)
		if err != nil {
			return nil
		}
		return img
	}
	var final *image.NRGBA
	geo := &render.Geometry{}
	switch st.Kind {
	case "snap":
		c := withDefaults(&SnapCmd{})
		c.File, c.Lines, c.FirstLine, c.Highlight, c.Lang = sp.resolve(st.File), st.Lines, st.FirstLine, st.HL, st.Lang
		c.Mark, c.MarkRe, c.MaxMarks = st.Mark, st.MarkRe, st.MaxMarks
		c.Redact, c.RedactRe, c.RedactKeep = redact, redactRe, st.RedactKeep
		c.Label, c.Context, c.WrapWidth, c.Title, c.Theme, c.Shadow = st.Caption, st.Context, st.WrapWidth, st.Title, o.themeName, st.Shadow
		if st.Chrome != "" {
			c.Chrome = st.Chrome
		}
		c.Output = out
		paths["source"] = c.File
		b, _ := buildSnap(c, sub, nil)
		if b == nil {
			return fail()
		}
		b.cfg.Geometry, b.cfg.NoRedactNote = geo, true
		if final, _ = renderSnap(b, sub); final == nil {
			return fail()
		}
		fs.boxVals = boxValues(geo, b.check)
		ss.Theme = b.cfg.Theme
		layer := func(v render.Variant) (*image.NRGBA, error) {
			cfg := *b.cfg
			cfg.Variant, cfg.Geometry, cfg.Warn = v, nil, nil
			return render.Render(&cfg)
		}
		ss.NoMarks, ss.Blank = variant(render.VariantNoMarks, layer), variant(render.VariantBlank, layer)
		ss.Animate = render.AnimReveal
	case "http":
		c := withDefaults(&HTTPCmd{})
		c.Request, c.Response, c.File = sp.resolve(st.Request), sp.resolve(st.Response), sp.resolve(st.File)
		c.ReqHL, c.ResHL, c.ReqLines, c.ResLines = st.HR, st.HS, st.NR, st.NS
		c.Mark, c.MarkRe, c.MaxMarks = st.Mark, st.MarkRe, st.MaxMarks
		c.Redact, c.RedactRe, c.RedactKeep = redact, redactRe, st.RedactKeep
		c.Label, c.Context, c.WrapWidth, c.Output = st.Caption, st.Context, st.WrapWidth, out
		paths["request"], paths["response"] = c.Request, c.Response
		if c.File != "" {
			paths["request"], paths["response"] = c.File, c.File
		}
		if st.Har != "" {
			req, res, cleanup, err := harTempFiles(st)
			if err != nil {
				return nil, fs, rep.fail(exitFail, kindOutput, "%s.har: %v", st.at, err)
			}
			defer cleanup()
			c.Request, c.Response = req, res
			ref := harRef(sp.resolve(st.Har), st.harIndex)
			paths["request"], paths["response"] = ref, ref
		}
		b, _ := buildHTTP(c, sub, nil)
		if b == nil {
			return fail()
		}
		// The panes' chrome speaks the flow's language, as the band does.
		b.cfg.Geometry, b.cfg.NoRedactNote, b.cfg.Lang = geo, true, o.lang
		// The story frames the panes and shows the status in its live chip.
		b.cfg.Frame, b.cfg.Badges = false, false
		if final, _ = renderHTTP(b, sub); final == nil {
			return fail()
		}
		fs.boxVals = boxValues(geo, b.check)
		// The panes have no window of their own: the story insets them.
		ss.Theme, ss.Card = render.BurpTheme, true
		layer := func(v render.Variant) (*image.NRGBA, error) {
			cfg := *b.cfg
			cfg.Variant, cfg.Geometry, cfg.Facts = v, nil, nil
			return render.RenderHTTP(&cfg)
		}
		ss.NoMarks, ss.Blank = variant(render.VariantNoMarks, layer), variant(render.VariantBlank, layer)
		both := b.cfg.Request != "" && b.cfg.Response != ""
		ss.Animate = render.AnimReveal
		if both && st.Anim != "reveal" {
			ss.Animate = render.AnimSend
		}
		if st.Anim == "send" && !both {
			forwardWarnings(rep, sub, st.at, seen)
			return nil, fs, rep.fail(exitUsage, kindUsage, "%s.animate: \"send\" needs a request and a response; the capture holds one", st.at)
		}
		if len(st.Labels) == 2 && !both {
			forwardWarnings(rep, sub, st.at, seen)
			return nil, fs, rep.fail(exitUsage, kindUsage, "%s.labels: two labels name a request and its response; the capture holds one", st.at)
		}
		// The status chip comes with the response, sent on screen or not.
		ss.StatusChip = b.cfg.Response != ""
		// The chip says what the image says: nothing, if the status line
		// is redacted there.
		lits := slices.Concat(rep.secrets, sub.secrets, sub.fragOnly)
		res := slices.Concat(rep.secretRes, sub.secretRes)
		if s := chipStatus(b.cfg.Response, lits, res); s != "" && rep.scrub(s) == s && sub.scrub(s) == s {
			ss.Status = s
		}
		// The description names the endpoint and the status, under the
		// same rule as the chip.
		if t := httpTarget(b.cfg.Request, lits, res); t != "" && rep.scrub(t) == t && sub.scrub(t) == t {
			fs.target = t
		}
		fs.status = ss.Status
	case "term":
		c := withDefaults(&TermCmd{})
		c.File = sp.resolve(st.File)
		c.Mark, c.MarkRe, c.MaxMarks = st.Mark, st.MarkRe, st.MaxMarks
		c.Redact, c.RedactRe, c.RedactKeep = redact, redactRe, st.RedactKeep
		c.Label, c.Theme, c.Shadow, c.Output = st.Caption, o.themeName, st.Shadow, out
		if st.WrapWidth > 0 {
			c.WrapWidth = st.WrapWidth
		}
		if st.Title != "" {
			c.Title = st.Title
		}
		if st.Chrome != "" {
			c.Chrome = st.Chrome
		}
		paths["transcript"] = c.File
		t, _ := buildTerm(c, sub, nil)
		if t == nil {
			return fail()
		}
		t.geo, t.noRedactNote = geo, true
		if final, _ = renderTerminal(t, sub); final == nil {
			return fail()
		}
		fs.boxVals = boxValues(geo, t.check)
		ss.Theme = t.theme
		layer := func(v render.Variant) (*image.NRGBA, error) {
			cfg := terminalConfig(t, sub)
			cfg.Variant, cfg.Geometry, cfg.Warn = v, nil, nil
			return render.Render(cfg)
		}
		ss.NoMarks, ss.Blank = variant(render.VariantNoMarks, layer), variant(render.VariantBlank, layer)
		ss.TypeLines = map[int]bool{}
		for _, l := range t.lines {
			var b strings.Builder
			for _, tok := range l.Tokens {
				b.WriteString(tok.Text)
			}
			if !l.IsGap && strings.HasPrefix(b.String(), promptPrefix) {
				ss.TypeLines[l.LineNum] = true
			}
		}
		ss.Animate = render.AnimType
		if st.Anim == "reveal" {
			ss.Animate = render.AnimReveal
		}
	case "image":
		in, err := readFlowInput(sp.resolve(st.File))
		if err != nil {
			return nil, fs, rep.fail(exitInput, kindInput, "%s.file: %v", st.at, err)
		}
		// A PNG is shown as it is: the spec's needles never reach its
		// pixels. Say so, and say what the PNG records of its own.
		if len(redact)+len(redactRe) > 0 {
			rec := "it records no redactions of its own"
			if r, err := strconv.Atoi(in.meta["taker:redactions"]); err == nil && r > 0 {
				rec = fmt.Sprintf("it records %d redaction(s) of its own", r)
			}
			rep.warn("spec redact does not apply to image step %d (%s); render it with --redact first", i+1, rec)
		}
		final = toNRGBA(in.img)
		if st.URL != "" {
			// The address is drawn as typed, where no box can go.
			if rep.scrub(st.URL) != st.URL {
				return nil, fs, rep.fail(exitUsage, kindUsage, "%s.url: holds a value that redact or redact_re hides; the address bar cannot box it", st.at)
			}
			framed, err := render.FrameBrowser(final, st.URL, o.theme)
			if err != nil {
				return nil, fs, rep.fail(exitFail, kindOutput, "%s: %v", st.at, err)
			}
			final = framed
			fs.URL = st.URL
		}
		ss.Final, ss.Animate = final, render.AnimNone
		fs.Path, fs.SHA256 = in.path, sha256Hex(in.data)
		fs.Width, fs.Height = final.Rect.Dx(), final.Rect.Dy()
		describeImageStep(rep, &fs, in)
		fs.Sources = []StepSource{{Name: "image", Path: in.path, SHA256: fs.SHA256}}
		rep.rep.SHA256 = append(rep.rep.SHA256, SourceHash{Name: fmt.Sprintf("step%d:image", i+1), Sum: fs.SHA256})
		fs.Animate = string(render.AnimNone)
		return ss, fs, 0
	}
	if st.Anim == "none" || ss.NoMarks == nil || ss.Blank == nil {
		ss.Animate = render.AnimNone
	}
	elapsedNote(rep, st, ss)
	if st.ElapsedMS >= 0 && !st.elapsedFromHAR && (ss.Animate == render.AnimNone || !ss.StatusChip) {
		rep.warn("%s.elapsed_ms: no status chip shows it (the step has no response, or plays none)", st.at)
	}
	if ss.Animate != render.AnimNone {
		ss.Geo = geo
	}
	ss.Final = final
	fs.boxGeo = geo
	forwardWarnings(rep, sub, st.at, seen)
	for _, h := range sub.rep.SHA256 {
		fs.Sources = append(fs.Sources, StepSource{Name: h.Name, Path: paths[h.Name], SHA256: h.Sum})
		rep.rep.SHA256 = append(rep.rep.SHA256, SourceHash{Name: fmt.Sprintf("step%d:%s", i+1, h.Name), Sum: h.Sum})
	}
	if len(fs.Sources) > 0 {
		fs.Path, fs.SHA256 = fs.Sources[0].Path, fs.Sources[0].SHA256
	}
	fs.Width, fs.Height = final.Rect.Dx(), final.Rect.Dy()
	mode, ver, red := st.Kind, version, sub.rep.Redactions
	fs.TakerMode, fs.TakerVersion, fs.Redactions = &mode, &ver, &red
	ss.Redactions, ss.RedactAsked = red, len(redact)+len(redactRe) > 0
	fs.Marks = sub.rep.Marks
	fs.Animate = string(ss.Animate)
	return ss, fs, 0
}

// forwardWarnings hands a step's caveats to the flow's report, each once.
func forwardWarnings(rep, sub *reporter, at string, seen map[string]bool) {
	for _, w := range sub.rep.Warnings {
		if seen[w] {
			continue
		}
		seen[w] = true
		rep.warn("%s: %s", at, w)
	}
}

// describeImageStep fills what a finished PNG says about itself, as the
// PNG-arguments mode does.
func describeImageStep(rep *reporter, st *FlowStep, in flowInput) {
	if v, ok := in.meta["taker:version"]; ok {
		st.TakerVersion = &v
		if m := takerModeOf(in.meta); m != "" {
			st.TakerMode = &m
		}
		if r, err := strconv.Atoi(in.meta["taker:redactions"]); err == nil && r >= 0 {
			st.Redactions = &r
		} else {
			rep.warn("%s does not record its redaction count (rendered by an older taker); redactions leaves it out", in.path)
		}
		return
	}
	rep.warn("%s is not a taker image; its redactions were not checked by taker", in.path)
}

func toNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok && n.Rect.Min == (image.Point{}) {
		return n
	}
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Rect, img, b.Min, draw.Src)
	return out
}

// playStory checks the narration fits, encodes the story and writes it.
// beatAt names a beat for an error: "steps[1].say[0]".
func playStory(cmd *FlowCmd, rep *reporter, o *flowOpts, steps []render.StoryStep, reports []FlowStep,
	beatAt func(i, j int) string) int {
	render.EvenHeights(steps)
	lay, err := render.LayoutStory(steps)
	if ne := (*render.NarrationError)(nil); errors.As(err, &ne) {
		return narrationIssues(rep, steps, beatAt)
	}
	if err != nil {
		return rep.fail(exitFail, kindOutput, "%v", err)
	}
	if o.stamp != "" {
		lay.Height += render.StampH()
	}
	if lay.Width > render.MaxImageSide || lay.Height > render.MaxImageSide {
		rep.helpf("render the tallest step with fewer lines, or split the flow")
		return rep.fail(exitRefused, kindRefused, "the flow needs a %dx%d canvas, past the %dpx browsers can decode",
			lay.Width, lay.Height, render.MaxImageSide)
	}
	if lay.Height > render.WarnImageSide {
		rep.warn("the flow is %dpx tall; shorter steps make it readable", lay.Height)
	}
	// The voice reads the lines first: each beat then waits for its own.
	var voiceClips []voiceClip
	var voiceFloor func(step, beat int) float64
	if cmd.Voice != "" && !cmd.DryRun {
		clips, dir, vr, err := prepareVoice(cmd, o.lang, reports)
		if errors.Is(err, errNoTTS) {
			rep.helpf("install a speech program: macOS has say; elsewhere, espeak-ng (apt install espeak-ng)")
			return rep.fail(exitFail, kindOutput, "--voice: no text-to-speech program (say, espeak-ng) is on PATH")
		}
		if err != nil {
			return rep.fail(exitFail, kindOutput, "--voice: %v", err)
		}
		defer os.RemoveAll(dir)
		voiceClips, voiceFloor, rep.rep.Voice = clips, voiceNeed(clips), vr
	} else if cmd.Voice != "" {
		rep.note("dry run: the voice was not recorded, so the beats are timed for reading; a real run holds each beat until its line is said")
	}
	cfg := &render.StoryConfig{
		Steps: steps, Title: o.title, Theme: o.theme, Transition: o.transition, Speed: o.speed,
		HoldMS: o.holdMS, LastHoldMS: o.lastHoldMS, Loop: o.loop,
		Scale: cmd.Scale, BeatNeedMS: voiceFloor,
		FPS: cmd.FPS, Keyframes: cmd.Keyframes != "" || cmd.Storyboard != "",
		Intro: o.intro, Outro: o.outro, Stamp: narrationScrubber(rep)(o.stamp),
		Warn: func(msg string) { rep.warn("%s", msg) },
	}
	webm := isVideo(cmd.Output)
	vkind := videoKind(cmd.Output)
	var (
		timing    []render.StepTiming
		keys      []render.Keyframe
		data      []byte
		w, h      int
		frames    int
		duration  int
		renderErr error
	)
	rep.rep.Format = "gif"
	if webm {
		rep.rep.Format, rep.rep.FPS = strings.ToLower(vkind), cmd.FPS
		if o.loop != 0 {
			rep.warn("--loop applies to a GIF; a video's player decides whether it loops")
		}
		v, err := encodeWebM(cmd.Output, rep, cfg, cmd.Lossless, cmd.DryRun, webmMeta(o.title, flowProvenance(rep)))
		if errors.Is(err, errNoFFmpeg) {
			rep.helpf("install ffmpeg with libvpx-vp9 and libx264 (brew install ffmpeg, apt install ffmpeg)")
			rep.helpf("taker flow ... -o %s", strings.TrimSuffix(cmd.Output, filepath.Ext(cmd.Output))+".gif")
			rep.helpf("taker flow ... -o %s --keyframes DIR", strings.TrimSuffix(cmd.Output, filepath.Ext(cmd.Output))+".gif")
			return rep.fail(exitFail, kindOutput, "a %s needs ffmpeg on PATH, and none was found; write a .gif, or --keyframes for still PNGs", strings.ToLower(filepath.Ext(cmd.Output)))
		}
		if v != nil {
			timing, keys, w, h, frames, duration = v.Steps, v.Keyframes, v.Width, v.Height, v.Frames, v.DurationMS
		}
		renderErr = err
	} else {
		g, err := render.RenderStory(cfg)
		if g != nil {
			timing, keys, w, h, frames, duration = g.Steps, g.Keyframes, g.Width, g.Height, g.Frames, g.DurationMS
			data = gifWithComment(g.Data, flowProvenance(rep))
		}
		renderErr = err
	}
	if ce := (*render.CardError)(nil); errors.As(renderErr, &ce) {
		at := "intro." + ce.Field
		switch {
		case ce.Field == "title":
			at = "title"
		case ce.Field == "impact":
			at = fmt.Sprintf("stage %d impact", ce.Stage+1)
			if ce.Stage < len(o.impactAt) {
				at = o.impactAt[ce.Stage]
			}
		case ce.Outro:
			at = "outro." + ce.Field
		}
		return rep.fail(exitUsage, kindUsage, "%s: is wider than the card's %d px; shorten it", at, ce.Max)
	}
	if be := (*render.BeatError)(nil); errors.As(renderErr, &be) {
		return rep.fail(exitUsage, kindUsage, "%s.at: no moment %q in this step (it has %s)", beatAt(be.Step, be.Beat), be.At, strings.Join(be.Moments, ", "))
	}
	if renderErr != nil {
		if errors.Is(renderErr, errOutUsage) {
			return rep.fail(exitUsage, kindUsage, "%v", renderErr)
		}
		return rep.fail(exitFail, kindOutput, "render flow: %v", renderErr)
	}
	scrub := narrationScrubber(rep)
	for i := range reports {
		t := timing[i]
		start := t.StartMS
		reports[i].StartMS, reports[i].DurationMS = &start, t.EndMS-t.StartMS
		for _, p := range t.Phases {
			reports[i].Phases = append(reports[i].Phases, PhaseReport{Name: p.Name, StartMS: p.StartMS, EndMS: p.EndMS, Beat: p.Beat, Stage: p.Stage + 1})
		}
		res := &StepResolve{Marks: []ResolvedMark{}, Beats: []ResolvedBeat{}}
		marks := map[string]ResolvedMark{}
		for _, m := range t.Marks {
			text, line := steps[i].Geo.MarkText(m.Index)
			rm := ResolvedMark{Letter: m.Letter, Text: reportNarration(scrub(text)), Line: line}
			marks[m.Letter] = rm
			res.Marks = append(res.Marks, rm)
		}
		for j, b := range t.Beats {
			reports[i].cites = append(reports[i].cites, b.Cites)
			rb := ResolvedBeat{Moment: b.Moment, Marks: b.Cites, Style: b.Style, Fallback: b.Fallback, StartMS: b.StartMS, EndMS: b.EndMS}
			if j < len(steps[i].BeatFX) && steps[i].BeatFX[j].Line > 0 {
				line := steps[i].BeatFX[j].Line
				rb.Line = &line
				for len(reports[i].lines) < j {
					reports[i].lines = append(reports[i].lines, 0)
				}
				reports[i].lines = append(reports[i].lines, line)
				var vars []render.TraceVar
				if j < len(steps[i].BeatVars) {
					vars = steps[i].BeatVars[j]
				}
				for _, v := range vars {
					rb.Vars = append(rb.Vars, reportNarration(v.Name+" = "+v.Value))
				}
				// The values are the author's, not read from a debugger.
				rb.VarsAsserted = len(rb.Vars) > 0
			}
			if m, ok := marks[b.Pin]; ok {
				rb.Pin = &m
			}
			res.Beats = append(res.Beats, rb)
		}
		reports[i].Resolve = res
	}
	rep.rep.Steps = reports
	rep.rep.Transition = string(o.transition)
	rep.rep.Frames = frames
	rep.rep.DurationMS = duration
	verdict := ""
	if o.outro != nil {
		verdict = o.outro.Verdict
	}
	rep.rep.Description = flowDescription(reports, o.lang, verdict)
	// The description joins every step's beats: read as one text, it must
	// not form a value the beats only hold in pieces.
	if rep.splitSecret(func(s string) string { return s }, rep.rep.Description) {
		if webm && !cmd.DryRun {
			os.Remove(cmd.Output)
		}
		return rep.fail(exitUsage, kindUsage, "description: joining the beats forms a value that redact or redact_re hides; reword the beats around it")
	}
	kind := vkind
	if duration > storyWarnMS {
		rep.warn("one pass of the %s lasts %.0f s; shorter beats, fewer steps or a higher speed keep it watchable",
			kind, float64(duration)/1000)
	}
	if cmd.Keyframes != "" {
		kr, err := writeKeyframes(cmd.Keyframes, rep, keys, reports, cmd.DryRun)
		rep.rep.Keyframes = kr
		if err != nil {
			if errors.Is(err, errOutUsage) {
				return rep.fail(exitUsage, kindUsage, "%v", err)
			}
			return rep.fail(exitFail, kindOutput, "%v", err)
		}
	}
	if cmd.Storyboard != "" {
		if err := writeStoryboard(cmd.Storyboard, rep, o, keys, cmd.DryRun); err != nil {
			if errors.Is(err, errOutUsage) {
				return rep.fail(exitUsage, kindUsage, "%v", err)
			}
			return rep.fail(exitFail, kindOutput, "%v", err)
		}
	}
	if cmd.Subtitles != "" {
		if err := writeSubs(cmd.Subtitles, rep, rep.rep.Steps, cmd.DryRun); err != nil {
			return rep.fail(exitUsage, kindUsage, "%v", err)
		}
	}
	flowErgo(cmd, rep, o, cfg, timing, duration, beatAt)
	chapters := flowChapters(rep.rep.Steps, duration)
	if webm {
		rep.rep.Chapters = chapters
		if len(voiceClips) > 0 && !cmd.DryRun {
			if err := mixVoice(cmd.Output, voiceClips, rep.rep.Steps); err != nil {
				return rep.fail(exitFail, kindOutput, "--voice: %v", err)
			}
		}
		if !cmd.DryRun {
			if err := muxChapters(cmd.Output, chapters); err != nil {
				// The video is whole without them: say so and go on.
				rep.warn("the chapters were not written into the video: %v", err)
			}
		}
	}
	if cmd.HTML != "" {
		abs, err := filepath.Abs(cmd.HTML)
		if err != nil {
			abs = cmd.HTML
		}
		rep.rep.HTML = abs
		if !cmd.DryRun {
			if err := writeHTML(cmd.HTML, cmd.Output, rep, o.title, chapters); err != nil {
				if errors.Is(err, errOutUsage) {
					return rep.fail(exitUsage, kindUsage, "%v", err)
				}
				return rep.fail(exitFail, kindOutput, "--html: %v", err)
			}
		}
	}
	if webm {
		rep.rep.Width, rep.rep.Height = w, h
		if cmd.DryRun {
			rep.rep.Output = cmd.Output
			return rep.doneDrySize(w, h)
		}
		if fi, err := os.Stat(cmd.Output); err == nil && fi.Size() > webmWarnMiB<<20 {
			rep.warn("the %s is %.1f MiB, past the %d MiB an evidence slot takes; fewer steps or a higher speed make it lighter",
				vkind, float64(fi.Size())/(1<<20), webmWarnMiB)
		}
		return rep.done(cmd.Output)
	}
	if len(data) > flowWarnBytes {
		rep.warn("the GIF is %.1f MB; fewer or smaller steps, or --transition none, make it lighter",
			float64(len(data))/(1<<20))
	}
	if cmd.DryRun {
		rep.rep.Bytes = int64(len(data))
		rep.rep.Output = cmd.Output
		return rep.doneDrySize(w, h)
	}
	err = writeOutput(cmd.Output, ".gif", rep, func() ([]byte, error) { return data, nil })
	if err != nil {
		if errors.Is(err, errOutUsage) {
			return rep.fail(exitUsage, kindUsage, "%v", err)
		}
		return rep.fail(exitFail, kindOutput, "%v", err)
	}
	return rep.done(cmd.Output)
}

// checkBeatFX checks that each beat that points at the evidence has
// something to point at, in a step taker renders: a mark of that number,
// or of that letter (letters run across the flow, letter0 marks lettered
// by the steps before), which it resolves to the number in ss.BeatFX. A
// focus, zoom or callout without a pin may point at whole-line highlights.
func checkBeatFX(st *specStep, ss *render.StoryStep, letter0 int) error {
	marks, pins := 0, 0
	if ss.Geo != nil {
		marks, pins = len(ss.Geo.Marks), len(ss.Geo.Pinnable())
	}
	for j, fx := range st.SayFX {
		pin := ""
		if j < len(st.SayPin) {
			pin = st.SayPin[j]
		}
		if fx == (render.BeatFX{}) && pin == "" {
			continue
		}
		if fx.Line > 0 && fx.Pin == 0 && pin == "" {
			continue // a trace stop points at its line (checkTrace)
		}
		at := fmt.Sprintf("%s.say[%d]", st.at, j)
		switch {
		case st.Kind == "image":
			return fmt.Errorf("%s: an image step has no marks to point at; pin, callout, focus and zoom need a step taker renders", at)
		case marks == 0:
			return fmt.Errorf("%s: the step has no marks to point at; add \"mark\" or \"mark_re\"", at)
		case (fx.Pin > 0 || pin != "") && pins == 0:
			return fmt.Errorf("%s.pin: the step's highlights are whole lines, which take no pin; mark a value with \"mark\" or \"mark_re\"", at)
		case pin != "":
			n := render.MarkIndex(pin) - letter0
			if n < 0 || n >= pins {
				return fmt.Errorf("%s.pin: mark %s is not in this step, whose marks are %s", at, pin, markRange(letter0, pins))
			}
			ss.BeatFX[j].Pin = n + 1
		case fx.Pin > pins:
			return fmt.Errorf("%s.pin: the step has %d mark(s) (%s), got pin %d", at, pins, markRange(letter0, pins), fx.Pin)
		}
	}
	return nil
}

// markRange names a step's mark letters: "C", "C to E".
func markRange(letter0, n int) string {
	if n == 1 {
		return render.MarkLetter(letter0)
	}
	return render.MarkLetter(letter0) + " to " + render.MarkLetter(letter0+n-1)
}

// specCards checks the intro's and outro's words — drawn as typed, where no
// box can go, so one that holds a needle is refused like a title — and
// builds the cards and the stamp.
func specCards(sp *flowSpec, o *flowOpts, rep *reporter, norm func(string) string, hides func(string) bool) int {
	o.stamp = stampLine(o.lang, sp)
	o.stamp += capturedNote(o.lang, sp.CapturedAt)
	refuse := func(at string) int {
		return rep.fail(exitUsage, kindUsage, "%s: holds a value that redact or redact_re hides; a card cannot box it, so reword it", at)
	}
	var stages []render.CardStage
	var where []string
	impacts := false
	for i := range sp.Steps {
		st := &sp.Steps[i]
		if len(st.Impact) > len(st.Labels) {
			return rep.fail(exitUsage, kindUsage, "%s.impact: takes one line per stage, %d here, got %d", st.at, len(st.Labels), len(st.Impact))
		}
		for j := range st.Impact {
			st.Impact[j] = norm(st.Impact[j])
			at := st.at + ".impact"
			if len(st.Impact) > 1 {
				at = fmt.Sprintf("%s.impact[%d]", st.at, j)
			}
			if hides(st.Impact[j]) {
				return refuse(at)
			}
			if strings.ContainsFunc(st.Impact[j], func(r rune) bool { return unicode.IsControl(r) || r == render.RedactRune }) {
				return rep.fail(exitUsage, kindUsage, "%s: holds a control or private-use character; the card draws one line", at)
			}
		}
		// One line for a two-stage step goes with its last stage: the
		// response shows what the request did.
		off := len(st.Labels) - len(st.Impact)
		for j, l := range st.Labels {
			cs := render.CardStage{Label: l}
			at := st.at + ".impact"
			if k := j - off; k >= 0 {
				cs.Impact = st.Impact[k]
				impacts = true
				if len(st.Impact) > 1 {
					at = fmt.Sprintf("%s.impact[%d]", st.at, k)
				}
			}
			stages = append(stages, cs)
			where = append(where, at)
		}
	}
	o.impactAt = where
	if sp.Intro {
		if o.title == "" {
			return rep.fail(exitUsage, kindUsage, "intro: the card shows the flow's title; give \"title\"")
		}
		sum := norm(sp.Summary)
		if hides(sum) {
			return refuse("intro.summary")
		}
		o.intro = &render.StoryCard{Title: o.title, Summary: sum, Stages: stages, Lang: o.lang}
	}
	if sp.Outro {
		v := norm(sp.Verdict)
		if hides(v) {
			return refuse("outro.verdict")
		}
		o.outro = &render.StoryCard{Title: o.title, Stages: stages, Verdict: v, Lang: o.lang}
		if !sp.NoProvenance {
			// The same version and time the file's metadata records, in
			// the stamp's date form. The capture time is in the stamp below.
			f := "Generated with taker %s · %s"
			if o.lang == "es" {
				f = "Generado con taker %s · %s"
			}
			o.outro.Footnote = fmt.Sprintf(f, version, footDate(rep.rep.Generated))
		}
	} else if impacts {
		rep.warn("impact shows on the outro card; add \"outro\": true to show it")
	}
	return 0
}

// stampLine is the line at the foot of every frame: what the viewer is
// looking at. A flow of exchanges only is a replay of one; code, a
// terminal or an image beside them is evidence, not an exchange; a demo
// says its data is made up.
func stampLine(lang string, sp *flowSpec) string {
	es := lang == "es"
	if sp.Demo {
		if es {
			return "Demostración con datos inventados"
		}
		return "Demo with made-up data"
	}
	for _, st := range sp.Steps {
		if st.Kind != "http" {
			if es {
				return "Recreación de evidencia capturada"
			}
			return "Replay of captured evidence"
		}
	}
	if es {
		return "Recreación de un intercambio capturado"
	}
	return "Replay of a captured exchange"
}

// footDate is an RFC 3339 time as "2026-11-28 17:49 UTC", the stamp's form;
// anything else is kept as given.
func footDate(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	return t.UTC().Format("2006-01-02 15:04") + " UTC"
}

// capturedNote is " · captura 2026-11-27 14:03 UTC" (" · captured ..." in
// English), "" when the spec gives no capture time.
func capturedNote(lang string, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	word := "captured"
	if lang == "es" {
		word = "captura"
	}
	return " · " + word + " " + at.UTC().Format("2006-01-02 15:04") + " UTC"
}
