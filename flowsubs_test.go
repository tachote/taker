package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The caption track has one cue per beat with words, timed as it plays,
// never overlapping; a silent stop has none; markup characters are escaped
// in WebVTT.
func TestSubtitles(t *testing.T) {
	steps := []FlowStep{{
		Narration: []string{"First <b> & co.", "", "Third."},
		Resolve: &StepResolve{Beats: []ResolvedBeat{
			{StartMS: 1000, EndMS: 3500}, {StartMS: 3200, EndMS: 3900}, {StartMS: 3200, EndMS: 3723001},
		}},
	}}
	cues := flowCues(steps)
	if len(cues) != 2 || cues[0].end != 3200 {
		t.Fatalf("cues %+v", cues)
	}
	// A trace stop listed first plays last: cues come out in time order,
	// none ending before it starts.
	late := flowCues([]FlowStep{{
		Narration: []string{"Stop.", "First.", "Second."},
		Resolve: &StepResolve{Beats: []ResolvedBeat{
			{StartMS: 3000, EndMS: 4000}, {StartMS: 0, EndMS: 3500}, {StartMS: 1500, EndMS: 3000},
		}},
	}})
	if len(late) != 3 || late[0].text != "First." || late[2].text != "Stop." {
		t.Fatalf("cues out of order: %+v", late)
	}
	for _, c := range late {
		if c.end <= c.start {
			t.Errorf("cue %+v ends before it starts", c)
		}
	}
	vtt := renderSubs(cues, false)
	for _, want := range []string{"WEBVTT\n\n1\n00:00:01.000 --> 00:00:03.200\nFirst &lt;b&gt; &amp; co.\n", "2\n00:00:03.200 --> 01:02:03.001\nThird.\n"} {
		if !strings.Contains(vtt, want) {
			t.Errorf("vtt lacks %q:\n%s", want, vtt)
		}
	}
	srt := renderSubs(cues, true)
	if strings.Contains(srt, "WEBVTT") || !strings.Contains(srt, "1\n00:00:01,000 --> 00:00:03,200\nFirst <b> & co.\n") {
		t.Errorf("srt:\n%s", srt)
	}
}

// --subtitles writes the track beside the flow and the report names it;
// another extension is refused before anything renders.
func TestSubtitlesFlag(t *testing.T) {
	dir := traceDir(t)
	writeSpec(t, dir, "flow.json", traceSpec(obj{"redact": nil}))
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.gif", "--subtitles", "poc.vtt", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	if rep.Subtitles == nil || rep.Subtitles.Cues != 4 {
		t.Fatalf("subtitles %+v, want 4 cues (the silent stop has none)", rep.Subtitles)
	}
	data, err := os.ReadFile(filepath.Join(dir, "poc.vtt"))
	if err != nil || !strings.HasPrefix(string(data), "WEBVTT\n") || !strings.Contains(string(data), "customerId comes from the URL.") {
		t.Fatalf("poc.vtt: %v\n%s", err, data)
	}
	if strings.Contains(string(data), specSecret) {
		t.Error("the caption track holds the secret")
	}
	code, stdout, _ = runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.gif", "--subtitles", "poc.txt", "--json")
	if rep := decodeReport(t, stdout); code != exitUsage || rep.Error == nil || !strings.Contains(rep.Error.Message, "--subtitles must end in .vtt") {
		t.Fatalf("exit %d, %+v", code, rep.Error)
	}
}

// An MP4 is H.264 in yuv420p with an even size and the index first.
func TestMP4Args(t *testing.T) {
	args := ffmpegArgs(1001, 701, 30, false, [][2]string{{"title", "T"}}, "out.mp4", 1)
	for _, want := range []string{"libx264", "yuv420p", "+faststart", "title=T", "mp4"} {
		if !slices.Contains(args, want) {
			t.Errorf("mp4 args lack %q: %v", want, args)
		}
	}
	if i := slices.Index(args, "-vf"); i < 0 || !strings.HasPrefix(args[i+1], "pad=ceil(iw/2)*2:ceil(ih/2)*2") {
		t.Errorf("an odd canvas is not padded to an even one: %v", args)
	}
	if slices.Contains(ffmpegArgs(10, 10, 30, false, nil, "out.webm", 1), "libx264") {
		t.Error("a WebM is encoded as H.264")
	}
	if videoKind("a.MP4") != "MP4" || videoKind("a.webm") != "WebM" || videoKind("a.gif") != "GIF" || !isVideo("x.mp4") || isVideo("x.gif") {
		t.Error("video kinds")
	}
}

// --storyboard writes one PNG with every key frame and the report names it.
func TestStoryboardFlag(t *testing.T) {
	dir := traceDir(t)
	writeSpec(t, dir, "flow.json", traceSpec(nil))
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.gif", "--storyboard", "board.png", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	fi, err := os.Stat(filepath.Join(dir, "board.png"))
	if err != nil || fi.Size() == 0 || !strings.HasSuffix(rep.Storyboard, "board.png") {
		t.Fatalf("board.png: %v, report %q", err, rep.Storyboard)
	}
	code, stdout, _ = runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.gif", "--storyboard", "board.jpg", "--json")
	if rep := decodeReport(t, stdout); code != exitUsage || rep.Error == nil || !strings.Contains(rep.Error.Message, "--storyboard must end in .png") {
		t.Fatalf("exit %d, %+v", code, rep.Error)
	}
}

// --scale writes smaller frames; key frames keep their size; the video
// filter scales to an even size.
func TestScaleFlag(t *testing.T) {
	dir := traceDir(t)
	writeSpec(t, dir, "flow.json", traceSpec(nil))
	size := func(args ...string) (int, int) {
		code, stdout, stderr := runTaker(t, dir, append([]string{"flow", "--spec", "flow.json", "--json", "--dry-run"}, args...)...)
		if code != 0 {
			t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
		}
		rep := decodeReport(t, stdout)
		return rep.Width, rep.Height
	}
	w, h := size("-o", "poc.gif")
	sw, sh := size("-o", "poc.gif", "--scale", "0.5")
	if sw != (w+1)/2 && sw != w/2 || sh != (h+1)/2 && sh != h/2 {
		t.Errorf("scaled GIF %dx%d of %dx%d", sw, sh, w, h)
	}
	code, stdout, _ := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.gif", "--scale", "2", "--json")
	if rep := decodeReport(t, stdout); code != exitUsage || rep.Error == nil || !strings.Contains(rep.Error.Message, "--scale must be 0.25 to 1") {
		t.Fatalf("exit %d, %+v", code, rep.Error)
	}
	args := ffmpegArgs(1001, 701, 30, false, nil, "out.webm", 0.5)
	if i := slices.Index(args, "-vf"); i < 0 || !strings.HasPrefix(args[i+1], "scale=502:352:flags=lanczos,") {
		t.Errorf("scaled video filter: %v", args)
	}
	if strings.Contains(strings.Join(ffmpegArgs(1000, 700, 30, false, nil, "out.webm", 1), " "), "flags=lanczos,") {
		t.Error("an unscaled video is resampled")
	}
}

// A plain image flow honours --storyboard and --scale: they go through
// the narrated player, as --keyframes does.
func TestPNGFlowStoryboardAndScale(t *testing.T) {
	dir := traceDir(t)
	for _, n := range []string{"a.png", "b.png"} {
		if code, _, stderr := runTaker(t, dir, "term", "session.txt", "-o", n); code != 0 {
			t.Fatalf("%s: %s", n, stderr)
		}
	}
	code, stdout, stderr := runTaker(t, dir, "flow", "a.png", "b.png", "-o", "full.gif", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	full := decodeReport(t, stdout)
	code, stdout, stderr = runTaker(t, dir, "flow", "a.png", "b.png", "-o", "p.gif", "--storyboard", "sb.png", "--scale", "0.5", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	if _, err := os.Stat(filepath.Join(dir, "sb.png")); err != nil || rep.Storyboard == "" {
		t.Errorf("no storyboard: %v, report %q", err, rep.Storyboard)
	}
	if rep.Width >= full.Width || rep.Width < full.Width/2-2 {
		t.Errorf("scaled flow is %d wide, the full one %d", rep.Width, full.Width)
	}
}
