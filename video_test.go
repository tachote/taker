package main

import (
	"bytes"
	"errors"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// runTakerEnv is runTaker with PATH replaced.
func runTakerEnv(t *testing.T, dir, path string, args ...string) (int, string, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), takerMainEnv+"=1", "PATH="+path)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), stdout.String(), stderr.String()
	}
	if err != nil {
		t.Fatal(err)
	}
	return 0, stdout.String(), stderr.String()
}

// Without ffmpeg a WebM is refused with the way out, and nothing is
// written.
func TestFlowWebMWithoutFFmpeg(t *testing.T) {
	dir := specDir(t)
	writeSpec(t, dir, "flow.json", goodSpec())
	code, stdout, _ := runTakerEnv(t, dir, t.TempDir(), "flow", "--spec", "flow.json", "-o", "poc.webm", "--json")
	if code == 0 {
		t.Fatal("a WebM without ffmpeg succeeded")
	}
	rep := decodeReport(t, stdout)
	if rep.Error == nil || !strings.Contains(rep.Error.Message, "ffmpeg") || !strings.Contains(strings.Join(rep.Help, "\n"), ".gif") {
		t.Errorf("error %+v, help %q", rep.Error, rep.Help)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".webm") {
			t.Errorf("left %s behind", e.Name())
		}
	}
}

// A WebM is VP9 in a Matroska file, the frames the story plays at --fps,
// and the report carries the caption and the key frames.
func TestFlowWebM(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	dir := specDir(t)
	writeSpec(t, dir, "flow.json", goodSpec())
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.webm", "--fps", "12",
		"--keyframes", "keys", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	data, err := os.ReadFile(filepath.Join(dir, "poc.webm"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte{0x1a, 0x45, 0xdf, 0xa3}) || bytes.Contains(data, []byte(specSecret)) {
		t.Errorf("not a clean WebM: % x", data[:4])
	}
	if rep.Format != "webm" || rep.FPS != 12 || rep.Width%2 != 0 || rep.Height%2 != 0 || rep.Bytes != int64(len(data)) {
		t.Errorf("format %q fps %d size %dx%d bytes %d", rep.Format, rep.FPS, rep.Width, rep.Height, rep.Bytes)
	}
	if want := rep.DurationMS * 12 / 1000; rep.Frames < want-1 || rep.Frames > want+1 {
		t.Errorf("%d frames for %d ms at 12 fps", rep.Frames, rep.DurationMS)
	}
	if !strings.HasPrefix(rep.Description, "Paso 1 Request (POST /oauth2/token, 200 OK): ") || strings.Contains(rep.Description, specSecret) ||
		!strings.Contains(rep.Description, "secret [redactado S1].") || !strings.Contains(rep.Description, "With [redactado S2] anyone") || strings.ContainsAny(rep.Description, "«»…`<>–→") {
		t.Errorf("description %q", rep.Description)
	}
	// One per stage, each listing the stage's beats, named after it.
	if len(rep.Keyframes) != 3 {
		t.Fatalf("keyframes %+v", rep.Keyframes)
	}
	for i, want := range []struct {
		name  string
		beats []int
	}{{"paso1-request.png", []int{1, 2}}, {"paso2-code.png", []int{1}}, {"paso3-effect.png", []int{1}}} {
		k := rep.Keyframes[i]
		if filepath.Base(k.Path) != want.name || !slices.Equal(k.Beats, want.beats) || k.Stage != i+1 || k.Card {
			t.Errorf("keyframe %d: %+v, want %s with beats %v", i, k, want.name, want.beats)
		}
	}
	for _, k := range rep.Keyframes {
		raw, err := os.ReadFile(k.Path)
		if err != nil {
			t.Fatal(err)
		}
		meta, err := pngText(raw)
		if err != nil {
			t.Fatal(err)
		}
		if meta["taker:mode"] != "flow-keyframe" || meta["taker:redactions"] == "" || strings.Contains(string(raw), specSecret) {
			t.Errorf("%s: meta %v", k.Path, meta)
		}
		if _, err := png.Decode(bytes.NewReader(raw)); err != nil {
			t.Error(err)
		}
	}
	if out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name,pix_fmt", "-of", "csv=p=0",
		filepath.Join(dir, "poc.webm")).Output(); err == nil && strings.TrimSpace(string(out)) != "vp9,yuv420p" {
		t.Errorf("ffprobe: %q", out)
	}
}

func TestFlowWebMFlags(t *testing.T) {
	dir := specDir(t)
	writeSpec(t, dir, "flow.json", goodSpec())
	for _, args := range [][]string{
		{"-o", "poc.mov"},
		{"-o", "poc.mp4", "--webm-lossless"},
		{"-o", "poc.webm", "--fps", "5"},
		{"-o", "poc.webm", "--fps", "120"},
	} {
		code, stdout, _ := runTaker(t, dir, append([]string{"flow", "--spec", "flow.json", "--json"}, args...)...)
		if code != exitUsage {
			t.Errorf("%v: exit %d\n%s", args, code, stdout)
		}
	}
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.webm", "--dry-run", "--json")
	rep := decodeReport(t, stdout)
	if code != 0 || !rep.DryRun || rep.Format != "webm" || rep.Frames == 0 || !strings.Contains(stderr, "WebM") {
		t.Errorf("dry run: exit %d %+v %s", code, rep, stderr)
	}
}

func TestFlowDescription(t *testing.T) {
	steps := []FlowStep{
		{Label: "Petición", Labels: []string{"Petición", "Respuesta"}, Narration: []string{"Pide un token con <redacted>…", "Vuelve «admin»"},
			Phases: []PhaseReport{{Name: "request", Beat: 0, Stage: 1}, {Name: "send", Beat: -1, Stage: 1}, {Name: "response", Beat: 1, Stage: 2}}},
		{Label: "Efecto", Narration: []string{"Lista `todo` – y ya → fin"}, Phases: []PhaseReport{{Name: "cmd:1", Beat: 0, Stage: 3}}},
		{Label: "Sin voz", Phases: []PhaseReport{{Name: "show", Beat: -1, Stage: 4}}},
	}
	got := flowDescription(steps, "es", "Crítico")
	want := "Paso 1 Petición: Pide un token con [redactado]... Paso 2 Respuesta: Vuelve \"admin\". Paso 3 Efecto: Lista 'todo' - y ya a fin. Paso 4 Sin voz. Crítico."
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	long := []FlowStep{{Label: "x", Narration: []string{strings.Repeat("palabra ", 120)}}}
	if d := flowDescription(long, "en", ""); len([]rune(d)) > 500 || !strings.HasSuffix(d, "...") || !strings.HasPrefix(d, "Step 1") {
		t.Errorf("long: %d runes, %q", len([]rune(d)), d[len(d)-20:])
	}
}

// An intro and an outro are key frames of their own; the outro's verdict
// closes the caption, and no card carries a needle.
func TestFlowCards(t *testing.T) {
	dir := specDir(t)
	s := goodSpec()
	s["intro"] = obj{"summary": "Un secreto basta para un token de administración."}
	s["outro"] = obj{"verdict": "Impacto: escalada a admin"}
	steps := s["steps"].([]any)
	steps[0].(obj)["impact"] = "El token trae write:admin."
	steps[2].(obj)["impact"] = "Cualquiera lista los admins."
	writeSpec(t, dir, "flow.json", s)
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.gif", "--keyframes", "keys", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	if !strings.HasSuffix(rep.Description, "Impacto: escalada a admin.") {
		t.Errorf("description %q", rep.Description)
	}
	var names []string
	for _, k := range rep.Keyframes {
		names = append(names, filepath.Base(k.Path))
		raw, err := os.ReadFile(k.Path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(specSecret)) {
			t.Errorf("%s carries the secret", k.Path)
		}
		if k.Card {
			meta, err := pngText(raw)
			if err != nil {
				t.Fatal(err)
			}
			if meta["taker:redactions"] != "0" || !strings.HasPrefix(meta["taker:keyframe"], "card="+strings.TrimSuffix(filepath.Base(k.Path), ".png")) {
				t.Errorf("%s: meta %v", k.Path, meta)
			}
		}
	}
	if len(names) < 2 || names[0] != "intro.png" || names[len(names)-1] != "outro.png" {
		t.Errorf("keyframes %v", names)
	}
	// Without an outro the impact lines are not shown: a warning says so.
	delete(s, "outro")
	writeSpec(t, dir, "flow.json", s)
	code, stdout, stderr = runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.gif", "--json")
	if code != 0 || !strings.Contains(stdout+stderr, "impact shows on the outro card") {
		t.Errorf("exit %d, no warning\n%s%s", code, stdout, stderr)
	}
}

// A description too long for the form cuts the stages, never the verdict.
func TestFlowDescriptionKeepsVerdict(t *testing.T) {
	steps := []FlowStep{{Label: "Request", Narration: []string{strings.Repeat("The client sends a long story. ", 30)}}}
	d := flowDescription(steps, "en", "Impact: admins listed")
	if !strings.HasSuffix(d, "... Impact: admins listed.") || utf8.RuneCountInString(d) > captionMax {
		t.Errorf("description %q (%d runes)", d, utf8.RuneCountInString(d))
	}
}
