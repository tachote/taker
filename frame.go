package main

import (
	"errors"
	"strconv"
	"strings"
	"unicode"

	"github.com/tachote/taker/render"
)

// FrameCmd sets a screenshot in a browser window: a page's picture with
// the address it was taken at. The PNG's pixels are copied as they are;
// the address is the caller's statement, recorded as such.
type FrameCmd struct {
	File   string `arg:"" required:"" help:"The screenshot, a PNG."`
	URL    string `name:"url" required:"" help:"The address the window's bar shows, as the browser showed it. It is your statement of where the page was, not read from the PNG."`
	Output string `short:"o" default:"output.png" help:"Output PNG file path."`
	Theme  string `short:"T" default:"vscode-dark" help:"Color theme of the window. Use --list-themes to see options."`
	DryRun bool   `name:"dry-run" help:"Validate and report without writing the PNG."`
	JSON   bool   `name:"json" help:"Write a machine-readable report to stdout. Human messages stay on stderr."`
	TOON   bool   `name:"toon" help:"Write the report as TOON — same document, typically 25-40% fewer tokens than --json."`
}

func runFrame(cmd *FrameCmd, rep *reporter) int {
	theme, ok := render.Themes[cmd.Theme]
	if !ok {
		rep.helpf("taker --list-themes")
		return rep.fail(exitUsage, kindUsage, "unknown theme %q", cmd.Theme)
	}
	if cmd.URL == "" || strings.ContainsFunc(cmd.URL, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return rep.fail(exitUsage, kindUsage, "--url must be an address with no spaces or control characters, as the browser shows it")
	}
	if samePath(cmd.File, cmd.Output) {
		return rep.fail(exitUsage, kindUsage, "-o names the input; the screenshot would be overwritten by its own frame")
	}
	in, err := readFlowInput(cmd.File)
	if err != nil {
		return rep.fail(exitInput, kindInput, "%v", err)
	}
	img, err := render.FrameBrowser(toNRGBA(in.img), cmd.URL, theme)
	if err != nil {
		return rep.fail(exitFail, kindOutput, "%v", err)
	}
	// The frame shows what the PNG shows: its redactions are the frame's.
	if n, err := strconv.Atoi(in.meta["taker:redactions"]); err == nil {
		rep.rep.Redactions = n
	} else {
		rep.warn("%s is not a taker image; its redactions were not checked by taker", cmd.File)
	}
	rep.note("the address in the bar is the caller's statement; it is not read from the screenshot")
	if cmd.DryRun {
		return rep.doneDry(img)
	}
	if err := writePNG(img, cmd.Output, rep); err != nil {
		if errors.Is(err, errOutUsage) {
			return rep.fail(exitUsage, kindUsage, "%v", err)
		}
		return rep.fail(exitFail, kindOutput, "%v", err)
	}
	return rep.done(cmd.Output)
}
