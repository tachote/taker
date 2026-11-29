package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/tachote/taker/render"
)

// FlowCmd stitches finished taker images into one animated GIF that walks a
// reviewer through them: the request, the response, the effect. It renders
// nothing itself — each step is drawn as the PNG holds it, so the redaction a
// step carries is the one applied when that step was rendered.
type FlowCmd struct {
	Images     []string `arg:"" name:"image" optional:"" help:"Without --spec: rendered taker PNGs, one per step, in order (2 to 8)."`
	Spec       string   `name:"spec" placeholder:"FILE" help:"Play the steps a JSON spec describes, with narration ('-' reads stdin). See --example-spec."`
	Example    bool     `name:"example-spec" help:"Print a complete example spec and exit."`
	SpecHelp   bool     `name:"spec-help" help:"Print every key a spec takes, with types and defaults, and exit."`
	Step       []string `short:"s" name:"step" sep:"none" help:"Label of the next step, in order; repeat -s per step (default: Step N)."`
	Output     string   `short:"o" default:"output.gif" help:"Output file: .gif, .webm (VP9, needs ffmpeg) for upload forms that refuse GIF, or .mp4 (H.264, needs ffmpeg) for a README, a chat or slides. With --spec and no -o: the spec's name with .webm, next to it (.gif when ffmpeg is missing)."`
	Transition string   `name:"transition" default:"fade" help:"How one step gives way to the next: fade, slide or none."`
	Hold       float64  `name:"hold" default:"2.5" help:"PNG steps: seconds each stays on screen (default 2.5). With --spec: seconds a step stays settled after its animation (default 1.2). 0.2 to 60."`
	LastHold   float64  `name:"last-hold" default:"0" help:"Seconds on the last step (default: twice --hold)."`
	Loop       int      `name:"loop" default:"0" help:"Times the GIF plays; 0 loops forever."`
	Theme      string   `short:"T" default:"vscode-dark" help:"Color theme of the step band. Use --list-themes to see options."`
	Say        []string `name:"say" sep:"none" help:"Narration for the next image, in order; repeat --say per image."`
	Scale      float64  `name:"scale" default:"1" help:"Size of the frames written, 0.25 to 1: 0.5 writes a flow half as wide and tall, a lighter file for a README or a chat. Key frames and the storyboard stay at full size."`
	Speed      float64  `name:"speed" default:"1" help:"Playback speed of a narrated flow: 2 plays twice as fast (0.25 to 4)."`
	Title      string   `name:"title" help:"Title at the left of the step band of a narrated flow."`
	FPS        int      `name:"fps" default:"30" help:"WebM: frames per second, 10 to 60 (default 30)."`
	Lossless   bool     `name:"webm-lossless" help:"WebM: lossless VP9 in yuv444p; larger, and some browsers cannot play it."`
	Storyboard string   `name:"storyboard" placeholder:"FILE.png" help:"Also write every stage's key frame (and the cards) on one sheet: the whole flow in one PNG, for a README or a report."`
	Voice      string   `name:"voice" placeholder:"NAME" help:"Read the narration aloud into a .webm or .mp4 with the machine's own text-to-speech (say on macOS, espeak-ng elsewhere): 'auto' picks a voice for the flow's language, or name one. Each beat waits for its line. Nothing leaves the machine."`
	HTML       string   `name:"html" placeholder:"FILE.html" help:"Also write the flow as one page that plays offline: the video, its captions and a button per chapter. Needs a .webm or .mp4 output."`
	Subtitles  string   `name:"subtitles" placeholder:"FILE" help:"Also write the narration as a caption track, one cue per beat: FILE.vtt (WebVTT) or FILE.srt."`
	Keyframes  string   `name:"keyframes" placeholder:"DIR" help:"Also write one PNG per stage of the band (its last settled frame), and the intro and outro cards, into DIR."`
	DryRun     bool     `name:"dry-run" help:"Build the GIF and report without writing it."`
	JSON       bool     `name:"json" help:"Write a machine-readable report to stdout. Human messages stay on stderr."`
	TOON       bool     `name:"toon" help:"Write the report as TOON — same document, typically 25-40% fewer tokens than --json."`
}

const (
	flowMinHold = 0.2
	flowMaxHold = 60.0
	// A GIF stores the loop count in 16 bits.
	flowMaxLoop = 65535
	// Past this a GIF is a chore to attach to a report or open in a ticket.
	flowWarnBytes = 10 << 20
)

// flowInput is one step as read off disk.
type flowInput struct {
	path string
	data []byte
	img  image.Image
	meta map[string]string
}

func runFlow(cmd *FlowCmd, rep *reporter) int {
	argv := os.Args[1:]
	if cmd.Example {
		fmt.Fprint(rep.out, exampleSpec)
		return exitOK
	}
	if cmd.SpecHelp {
		fmt.Fprint(rep.out, specHelp)
		return exitOK
	}
	if cmd.Spec != "" {
		if len(cmd.Images) > 0 || len(cmd.Step) > 0 || len(cmd.Say) > 0 {
			rep.helpf("put the images, labels and narration in the spec's steps")
			return rep.fail(exitUsage, kindUsage, "--spec takes no images, -s or --say")
		}
		return runFlowSpec(cmd, rep, argv)
	}
	example := "taker flow request.png response.png effect.png -s Request -s Response -s Effect -o poc.gif"
	n := len(cmd.Images)
	if n < render.MinFlowSteps || n > render.MaxFlowSteps {
		rep.helpf("%s", example)
		return rep.fail(exitUsage, kindUsage, "a flow takes %d to %d images, got %d",
			render.MinFlowSteps, render.MaxFlowSteps, n)
	}
	if len(cmd.Step) > n {
		rep.helpf("give one -s per image, in order; leave the last ones out to get Step N")
		return rep.fail(exitUsage, kindUsage, "%d step labels for %d images", len(cmd.Step), n)
	}
	// Kong drops an empty value from a string slice, which would shift every
	// later label onto the wrong step; the raw argv is the only place an
	// empty -s is still visible.
	if code := flowEmptyStep(rep, argv); code != 0 {
		return code
	}
	if len(cmd.Say) > n {
		rep.helpf("give one --say per image, in order")
		return rep.fail(exitUsage, kindUsage, "%d --say for %d images", len(cmd.Say), n)
	}
	for _, s := range cmd.Say {
		if strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || r == render.RedactRune }) {
			return rep.fail(exitUsage, kindUsage, "--say %q holds a control or private-use character", s)
		}
	}
	for _, l := range cmd.Step {
		if strings.ContainsFunc(l, unicode.IsControl) {
			return rep.fail(exitUsage, kindUsage, "step label %q holds a control character; the band draws one line", l)
		}
	}
	if code := flowOutputOK(cmd, rep, nil); code != 0 {
		return code
	}
	tr := render.Transition(strings.ToLower(cmd.Transition))
	if tr != render.TransitionFade && tr != render.TransitionSlide && tr != render.TransitionNone {
		return rep.fail(exitUsage, kindUsage, "--transition must be fade, slide or none, got %q", cmd.Transition)
	}
	if !(cmd.Hold >= flowMinHold && cmd.Hold <= flowMaxHold) {
		return rep.fail(exitUsage, kindUsage, "--hold must be %g to %g seconds, got %g", flowMinHold, flowMaxHold, cmd.Hold)
	}
	lastHold := cmd.LastHold
	if lastHold == 0 {
		// The last step is where the effect is: it stays long enough to read
		// before the walk starts over.
		lastHold = 2 * cmd.Hold
	} else if !(lastHold >= flowMinHold && lastHold <= 2*flowMaxHold) {
		return rep.fail(exitUsage, kindUsage, "--last-hold must be %g to %g seconds, got %g", flowMinHold, 2*flowMaxHold, lastHold)
	}
	if cmd.Loop < 0 || cmd.Loop > flowMaxLoop {
		return rep.fail(exitUsage, kindUsage, "--loop must be 0 (forever) to %d, got %d", flowMaxLoop, cmd.Loop)
	}
	// Any theme, the HTTP-only ones included: those are refused elsewhere
	// because their syntax colours only cover the HTTP lexer, and the band
	// has no syntax to colour. A flow of Burp captures can take Burp's
	// orange.
	theme, ok := render.Themes[strings.ToLower(cmd.Theme)]
	if !ok {
		themeHelp(rep)
		return rep.fail(exitUsage, kindUsage, "unknown theme %q", cmd.Theme)
	}

	inputs := make([]flowInput, n)
	for i, path := range cmd.Images {
		in, err := readFlowInput(path)
		if err != nil {
			return rep.fail(exitInput, kindInput, "%v", err)
		}
		inputs[i] = in
	}

	labels := make([]string, n)
	steps := make([]image.Image, n)
	total := 0
	for i, in := range inputs {
		labels[i] = "Step " + strconv.Itoa(i+1)
		if i < len(cmd.Step) && cmd.Step[i] != "" {
			labels[i] = cmd.Step[i]
		}
		steps[i] = in.img
		b := in.img.Bounds()
		st := FlowStep{
			Path:   in.path,
			Label:  labels[i],
			SHA256: sha256Hex(in.data),
			Width:  b.Dx(),
			Height: b.Dy(),
		}
		if v, ok := in.meta["taker:version"]; ok {
			st.TakerVersion = &v
			if m := takerModeOf(in.meta); m != "" {
				st.TakerMode = &m
			}
			if r, err := strconv.Atoi(in.meta["taker:redactions"]); err == nil && r >= 0 {
				st.Redactions = &r
				total += r
			} else {
				rep.warn("%s does not record its redaction count (rendered by an older taker); redactions leaves it out", in.path)
			}
		} else {
			// Not refused: a screenshot from elsewhere can belong in the walk.
			// But taker only vouches for what it rendered, and the reader of
			// the report has to know which step that is not.
			rep.warn("%s is not a taker image; its redactions were not checked by taker", in.path)
		}
		rep.rep.Steps = append(rep.rep.Steps, st)
		rep.rep.SHA256 = append(rep.rep.SHA256, SourceHash{Name: "step" + strconv.Itoa(i+1), Sum: st.SHA256})
	}
	// The boxes the GIF shows are the boxes its steps carry. A step whose
	// count is unknown adds nothing here; its steps[] entry says null.
	rep.rep.Redactions = total
	rep.rep.Transition = string(tr)

	// A WebM or key frames come from the narrated player, which samples
	// frames at a fixed rate; without --say it shows each image as it is.
	if len(cmd.Say) > 0 || isVideo(cmd.Output) || cmd.Keyframes != "" || cmd.Storyboard != "" || cmd.HTML != "" || cmd.Scale != 1 {
		return sayFlow(cmd, rep, argv, steps, labels)
	}
	lay := render.LayoutFlow(steps)
	if lay.Width > render.MaxImageSide || lay.Height > render.MaxImageSide {
		rep.helpf("render the tallest step with fewer lines, or split the flow")
		return rep.fail(exitRefused, kindRefused, "the flow needs a %dx%d canvas, past the %dpx browsers can decode",
			lay.Width, lay.Height, render.MaxImageSide)
	}
	if lay.Height > render.WarnImageSide {
		rep.warn("the flow is %dpx tall; shorter steps make it readable", lay.Height)
	}

	g, err := render.RenderFlow(&render.FlowConfig{
		Steps:      steps,
		Labels:     labels,
		Theme:      theme,
		Transition: tr,
		HoldMS:     int(math.Round(cmd.Hold * 1000)),
		LastHoldMS: int(math.Round(lastHold * 1000)),
		Loop:       cmd.Loop,
	})
	if err != nil {
		return rep.fail(exitFail, kindOutput, "render flow: %v", err)
	}
	data := gifWithComment(g.Data, flowProvenance(rep))
	rep.rep.Frames = g.Frames
	rep.rep.DurationMS = g.DurationMS
	if len(data) > flowWarnBytes {
		rep.warn("the GIF is %.1f MB; fewer or smaller steps, or --transition none, make it lighter",
			float64(len(data))/(1<<20))
	}
	if cmd.DryRun {
		// The size is exact — the bytes exist, they are just not written —
		// and it is the number a preflight checks against an upload limit.
		rep.rep.Bytes = int64(len(data))
		rep.rep.Output = cmd.Output
		return rep.doneDrySize(g.Width, g.Height)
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

// flowEmptyStep refuses an -s given an empty value. argv is taker's own part
// of the command line.
func flowEmptyStep(rep *reporter, argv []string) int {
	for i, a := range argv {
		empty := false
		switch {
		case a == "-s" || a == "--step":
			empty = i+1 >= len(argv) || argv[i+1] == ""
		case a == "--step=" || a == "-s=":
			empty = true
		case a == "--say":
			if i+1 >= len(argv) || argv[i+1] == "" {
				rep.helpf("leave --say out for the last images to show them without narration")
				return rep.fail(exitUsage, kindUsage, "--say needs a non-empty value")
			}
		case a == "--say=":
			rep.helpf("leave --say out for the last images to show them without narration")
			return rep.fail(exitUsage, kindUsage, "--say needs a non-empty value")
		}
		if empty {
			rep.helpf("leave -s out for a step to get its default label, Step N")
			return rep.fail(exitUsage, kindUsage, "%s needs a non-empty value", strings.TrimSuffix(a, "="))
		}
	}
	return 0
}

// readFlowInput reads one step. Only PNGs are taken: a taker image is one,
// and a JPEG has already lost the pixels the GIF is meant to show.
func readFlowInput(path string) (flowInput, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return flowInput{}, err
	}
	if !bytes.HasPrefix(data, pngSignature) {
		return flowInput{}, fmt.Errorf("%s is not a PNG image", path)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return flowInput{}, fmt.Errorf("%s: %v", path, err)
	}
	meta, err := pngText(data)
	if err != nil {
		return flowInput{}, fmt.Errorf("%s: %v", path, err)
	}
	return flowInput{path: path, data: data, img: img, meta: meta}, nil
}

// takerModeOf names the command that rendered a taker image. Images from
// before taker:mode existed are told apart by the hash keys each mode writes.
func takerModeOf(meta map[string]string) string {
	if m := meta["taker:mode"]; m != "" {
		return m
	}
	_, src := meta["taker:sha256"]
	_, req := meta["taker:sha256:request"]
	_, res := meta["taker:sha256:response"]
	_, tr := meta["taker:sha256:transcript"]
	_, ex := meta["taker:exec"]
	switch {
	case src:
		return "snap"
	case req || res:
		return "http"
	case tr && ex:
		return "exec"
	case tr:
		return "term"
	}
	return ""
}

// flowProvenance is what the GIF says about itself, the flow's counterpart
// of a PNG's text chunks: version, time, command, and the hash of every
// step, so a GIF detached from its report still names the images it shows.
func flowProvenance(rep *reporter) [][2]string {
	meta := [][2]string{
		{"taker:version", version},
		{"taker:generated", rep.rep.Generated},
		{"taker:mode", "flow"},
	}
	if rep.rep.Command != "" {
		meta = append(meta, [2]string{"taker:command", rep.rep.Command})
	}
	for _, h := range rep.rep.SHA256 {
		meta = append(meta, [2]string{"taker:sha256:" + h.Name, h.Sum})
	}
	return slices.Clip(meta)
}

// sayFlow plays finished PNGs with narration: each image as it is — a PNG
// has no layers to play from — under the band that says what it shows.
func sayFlow(cmd *FlowCmd, rep *reporter, argv []string, imgs []image.Image, labels []string) int {
	o, code := storyOptions(cmd, rep, nil, argv)
	if o == nil {
		return code
	}
	steps := make([]render.StoryStep, len(imgs))
	for i, img := range imgs {
		steps[i] = render.StoryStep{Label: labels[i], Final: toNRGBA(img), Animate: render.AnimNone, ElapsedMS: -1}
		if i < len(cmd.Say) {
			steps[i].Beats = []string{rep.scrubTo(cmd.Say[i], string(render.RedactRune))}
			rep.rep.Steps[i].Narration = []string{reportNarration(steps[i].Beats[0])}
		}
	}
	return playStory(cmd, rep, o, steps, rep.rep.Steps, func(i, _ int) string { return fmt.Sprintf("--say #%d", i+1) })
}
