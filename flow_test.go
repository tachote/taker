package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// flowSteps renders three taker images in dir — the second with one
// redaction — and returns their names.
func flowSteps(t *testing.T, dir string) []string {
	t.Helper()
	writeFiles(t, dir, map[string]string{
		"a.txt": "$ curl -s https://api.example.com/v1/token\n{\"token\": \"tok_live_4xT9mK2pQ\"}\n",
		"b.txt": "$ curl -s https://api.example.com/v1/admin -H 'Authorization: tok_live_4xT9mK2pQ'\n200 OK\n",
		"c.txt": "$ id\nuid=0(root) gid=0(root)\n",
	})
	runs := [][]string{
		{"term", "a.txt", "-o", "1.png"},
		{"term", "b.txt", "--redact", "tok_live_4xT9mK2pQ", "-o", "2.png"},
		{"term", "c.txt", "-o", "3.png"},
	}
	for _, args := range runs {
		if code, _, stderr := runTaker(t, dir, args...); code != 0 {
			t.Fatalf("taker %v: exit %d: %s", args, code, stderr)
		}
	}
	return []string{"1.png", "2.png", "3.png"}
}

func writeSyntheticPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	img.SetNRGBA(1, 1, color.NRGBA{200, 0, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func decodeReport(t *testing.T, stdout string) Report {
	t.Helper()
	var rep Report
	if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
		t.Fatalf("report is not JSON: %v\n%s", err, stdout)
	}
	return rep
}

// gifComments returns the text of every Comment Extension in a GIF. The
// stdlib decoder skips them, so this walks the block structure itself.
func gifComments(t *testing.T, data []byte) []string {
	t.Helper()
	if len(data) < 13 || string(data[:3]) != "GIF" {
		t.Fatal("not a GIF")
	}
	p := 13
	if data[10]&0x80 != 0 {
		p += 3 << (int(data[10]&7) + 1)
	}
	subBlocks := func() []byte {
		var out []byte
		for data[p] != 0 {
			n := int(data[p])
			out = append(out, data[p+1:p+1+n]...)
			p += 1 + n
		}
		p++
		return out
	}
	var comments []string
	for p < len(data) {
		switch data[p] {
		case 0x3b:
			return comments
		case 0x21:
			label := data[p+1]
			p += 2
			body := subBlocks()
			if label == 0xfe {
				comments = append(comments, string(body))
			}
		case 0x2c:
			flags := data[p+9]
			p += 10
			if flags&0x80 != 0 {
				p += 3 << (int(flags&7) + 1)
			}
			p++ // LZW minimum code size
			subBlocks()
		default:
			t.Fatalf("unexpected GIF block 0x%02x at %d", data[p], p)
		}
	}
	t.Fatal("GIF has no trailer")
	return nil
}

func TestFlowWritesTheGIFAndReportsIt(t *testing.T) {
	dir := t.TempDir()
	steps := flowSteps(t, dir)
	args := append([]string{"flow"}, steps...)
	args = append(args, "-s", "Token", "-s", "Admin, with the token", "--hold", "0.5", "-o", "poc.gif", "--json")
	code, stdout, stderr := runTaker(t, dir, args...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	rep := decodeReport(t, stdout)
	data, err := os.ReadFile(filepath.Join(dir, "poc.gif"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("output is not a GIF: %v", err)
	}
	if rep.Mode != "flow" || !rep.OK || rep.Transition != "fade" {
		t.Errorf("mode %q ok %v transition %q", rep.Mode, rep.OK, rep.Transition)
	}
	if want, _ := filepath.Abs(filepath.Join(dir, "poc.gif")); rep.Output != want {
		// t.TempDir may sit behind a symlink; compare the file instead.
		if !samePath(rep.Output, filepath.Join(dir, "poc.gif")) {
			t.Errorf("output = %q, want %q", rep.Output, want)
		}
	}
	if rep.Bytes != int64(len(data)) || rep.OutputSHA256 != sha256Hex(data) {
		t.Errorf("bytes %d sha %s; the file is %d bytes, sha %s", rep.Bytes, rep.OutputSHA256, len(data), sha256Hex(data))
	}
	if rep.Width != g.Config.Width || rep.Height != g.Config.Height || rep.Frames != len(g.Image) {
		t.Errorf("report %dx%d %d frames; GIF %dx%d %d frames",
			rep.Width, rep.Height, rep.Frames, g.Config.Width, g.Config.Height, len(g.Image))
	}
	ms := 0
	for _, d := range g.Delay {
		ms += d * 10
	}
	if rep.DurationMS != ms {
		t.Errorf("duration_ms = %d, the GIF lasts %d", rep.DurationMS, ms)
	}
	if len(rep.Steps) != 3 {
		t.Fatalf("%d steps reported", len(rep.Steps))
	}
	wantLabels := []string{"Token", "Admin, with the token", "Step 3"}
	wantRedactions := []int{0, 1, 0}
	maxW, maxH := 0, 0
	for i, st := range rep.Steps {
		in, err := os.ReadFile(filepath.Join(dir, steps[i]))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		maxW, maxH = max(maxW, cfg.Width), max(maxH, cfg.Height)
		if st.Path != steps[i] || st.Label != wantLabels[i] || st.SHA256 != sha256Hex(in) ||
			st.Width != cfg.Width || st.Height != cfg.Height {
			t.Errorf("step %d = %+v", i+1, st)
		}
		if st.TakerMode == nil || *st.TakerMode != "term" || st.TakerVersion == nil || *st.TakerVersion != version {
			t.Errorf("step %d taker_mode %v taker_version %v", i+1, st.TakerMode, st.TakerVersion)
		}
		if st.Redactions == nil || *st.Redactions != wantRedactions[i] {
			t.Errorf("step %d redactions = %v, want %d", i+1, st.Redactions, wantRedactions[i])
		}
		if rep.SHA256[i].Name != "step"+strconv.Itoa(i+1) || rep.SHA256[i].Sum != st.SHA256 {
			t.Errorf("sha256[%d] = %+v", i, rep.SHA256[i])
		}
	}
	if rep.Width != maxW || rep.Height <= maxH {
		t.Errorf("canvas %dx%d for steps up to %dx%d", rep.Width, rep.Height, maxW, maxH)
	}
	if rep.Redactions != 1 || len(rep.Warnings) != 0 {
		t.Errorf("redactions %d warnings %v", rep.Redactions, rep.Warnings)
	}

	comments := gifComments(t, data)
	if len(comments) != 1 {
		t.Fatalf("%d comment extensions, want 1", len(comments))
	}
	lines := strings.Split(comments[0], "\n")
	for _, want := range []string{
		"taker:version=" + version,
		"taker:generated=" + rep.Generated,
		"taker:mode=flow",
		"taker:command=" + rep.Command,
		"taker:sha256:step1=" + rep.Steps[0].SHA256,
		"taker:sha256:step3=" + rep.Steps[2].SHA256,
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("GIF comment lacks %q:\n%s", want, comments[0])
		}
	}

	// Written like a PNG: a new file gets what any new file in the directory
	// gets, not the 0600 of a private temp file.
	fi, err := os.Stat(filepath.Join(dir, "poc.gif"))
	if err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(dir, "probe")
	f, err := os.OpenFile(probe, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	pi, _ := os.Stat(probe)
	if fi.Mode().Perm() != pi.Mode().Perm() {
		t.Errorf("GIF mode %v, a new file here gets %v", fi.Mode().Perm(), pi.Mode().Perm())
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, ".taker-*")); len(matches) > 0 {
		t.Errorf("temporary files left behind: %v", matches)
	}
}

func TestFlowUsageErrors(t *testing.T) {
	dir := t.TempDir()
	flowSteps(t, dir)
	png1, err := os.ReadFile(filepath.Join(dir, "1.png"))
	if err != nil {
		t.Fatal(err)
	}
	// An input that already ends in .gif, so -o can name it.
	if err := os.WriteFile(filepath.Join(dir, "step.gif"), png1, 0o644); err != nil {
		t.Fatal(err)
	}
	nine := slices.Repeat([]string{"1.png"}, 9)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"wrong extension", []string{"1.png", "2.png", "-o", "poc.png"}, "-o must end in .gif"},
		{"one image", []string{"1.png", "-o", "poc.gif"}, "2 to 8 images, got 1"},
		{"no image", []string{"-o", "poc.gif"}, "2 to 8 images, got 0"},
		{"nine images", append(nine, "-o", "poc.gif"), "2 to 8 images, got 9"},
		{"too many labels", []string{"1.png", "2.png", "-s", "a", "-s", "b", "-s", "c", "-o", "poc.gif"}, "3 step labels for 2 images"},
		{"output is an input", []string{"1.png", "step.gif", "-o", "step.gif"}, "-o must differ from the input"},
		{"output is an input, other spelling", []string{"1.png", "step.gif", "-o", "./step.GIF"}, ""},
		{"bad transition", []string{"1.png", "2.png", "--transition", "wipe", "-o", "poc.gif"}, "--transition must be"},
		{"zero hold", []string{"1.png", "2.png", "--hold", "0", "-o", "poc.gif"}, "--hold must be"},
		{"negative loop", []string{"1.png", "2.png", "--loop=-1", "-o", "poc.gif"}, "--loop must be"},
		{"empty label", []string{"1.png", "2.png", "-s", "", "-s", "b", "-o", "poc.gif"}, "-s needs a non-empty value"},
		{"unknown theme", []string{"1.png", "2.png", "-T", "nope", "-o", "poc.gif"}, `unknown theme "nope"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"flow"}, tc.args...)
			code, stdout, _ := runTaker(t, dir, append(args, "--json")...)
			if tc.name == "output is an input, other spelling" {
				// Case-insensitive file systems (macOS) see the same file;
				// elsewhere it is a new path. Either way step.gif survives.
				if got, _ := os.ReadFile(filepath.Join(dir, "step.gif")); !bytes.Equal(got, png1) {
					t.Fatal("the input was overwritten")
				}
				return
			}
			if code != exitUsage {
				t.Fatalf("exit %d, want %d\n%s", code, exitUsage, stdout)
			}
			rep := decodeReport(t, stdout)
			if rep.Error == nil || rep.Error.Kind != kindUsage || !strings.Contains(rep.Error.Message, tc.want) {
				t.Errorf("error = %+v, want a usage error containing %q", rep.Error, tc.want)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(dir, "poc.gif")); err == nil {
		t.Error("a refused run wrote poc.gif")
	}
}

func TestFlowInputErrors(t *testing.T) {
	dir := t.TempDir()
	flowSteps(t, dir)
	writeFiles(t, dir, map[string]string{"notes.png": "not a png at all\n"})
	for _, tc := range []struct {
		name, input, want string
	}{
		{"missing file", "nope.png", "nope.png"},
		{"not a PNG", "notes.png", "notes.png is not a PNG image"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, _ := runTaker(t, dir, "flow", "1.png", tc.input, "-o", "poc.gif", "--json")
			if code != exitInput {
				t.Fatalf("exit %d, want %d\n%s", code, exitInput, stdout)
			}
			rep := decodeReport(t, stdout)
			if rep.Error == nil || rep.Error.Kind != kindInput || !strings.Contains(rep.Error.Message, tc.want) {
				t.Errorf("error = %+v, want an input error naming %q", rep.Error, tc.want)
			}
		})
	}
}

// A PNG taker did not write is taken, but the report says its redactions
// were never checked.
func TestFlowWarnsAboutAForeignPNG(t *testing.T) {
	dir := t.TempDir()
	flowSteps(t, dir)
	writeSyntheticPNG(t, filepath.Join(dir, "shot.png"), 640, 200)
	code, stdout, stderr := runTaker(t, dir, "flow", "1.png", "shot.png", "-o", "poc.gif", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	rep := decodeReport(t, stdout)
	want := "shot.png is not a taker image; its redactions were not checked by taker"
	if !slices.Contains(rep.Warnings, want) || !strings.Contains(stderr, "warning: "+want) {
		t.Errorf("warnings %v, stderr %q; want %q", rep.Warnings, stderr, want)
	}
	st := rep.Steps[1]
	if st.TakerVersion != nil || st.TakerMode != nil || st.Redactions != nil {
		t.Errorf("foreign step carries taker fields: %+v", st)
	}
	if rep.Steps[0].TakerVersion == nil {
		t.Error("the taker step lost its version")
	}
}

func TestFlowDryRunWritesNothing(t *testing.T) {
	dir := t.TempDir()
	steps := flowSteps(t, dir)
	before, _ := os.ReadDir(dir)
	args := append(append([]string{"flow"}, steps...), "--transition", "slide", "-o", "poc.gif", "--dry-run", "--json")
	code, stdout, stderr := runTaker(t, dir, args...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	after, _ := os.ReadDir(dir)
	if len(after) != len(before) {
		t.Errorf("dry run changed the directory: %d entries, then %d", len(before), len(after))
	}
	rep := decodeReport(t, stdout)
	if !rep.DryRun || !rep.OK || rep.Bytes == 0 || rep.Frames == 0 || rep.DurationMS == 0 || rep.Width == 0 {
		t.Errorf("dry-run report = %+v", rep)
	}
	// It says where it would write, but hashes nothing: there is no file.
	if rep.OutputSHA256 != "" || rep.Output != "poc.gif" {
		t.Errorf("dry run: output %q sha %q", rep.Output, rep.OutputSHA256)
	}
	if !slices.Contains(rep.Help, "rerun without --dry-run to write the GIF") {
		t.Errorf("help = %v", rep.Help)
	}
}

// A canvas past the decodable size is refused before any frame is made.
func TestFlowRefusesAnOversizedCanvas(t *testing.T) {
	dir := t.TempDir()
	writeSyntheticPNG(t, filepath.Join(dir, "tall.png"), 8, 32000)
	writeSyntheticPNG(t, filepath.Join(dir, "short.png"), 8, 10)
	code, stdout, _ := runTaker(t, dir, "flow", "short.png", "tall.png", "-o", "poc.gif", "--json")
	if code != exitRefused {
		t.Fatalf("exit %d, want %d\n%s", code, exitRefused, stdout)
	}
	if rep := decodeReport(t, stdout); rep.Error == nil || rep.Error.Kind != kindRefused {
		t.Errorf("error = %+v", rep.Error)
	}
}

// The steps form one TOON table: every field is present on every row, null
// where a step has no value.
func TestFlowTOONStepsTable(t *testing.T) {
	dir := t.TempDir()
	flowSteps(t, dir)
	writeSyntheticPNG(t, filepath.Join(dir, "shot.png"), 640, 200)
	code, stdout, stderr := runTaker(t, dir, "flow", "1.png", "shot.png", "-T", "burp", "-o", "poc.gif", "--toon")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "steps[2]{path,label,sha256,width,height,taker_mode,taker_version,redactions}:") {
		t.Errorf("no steps table in:\n%s", stdout)
	}
	if !strings.Contains(stdout, ",null,null,null\n") {
		t.Errorf("the foreign step's row lacks its nulls:\n%s", stdout)
	}
}

// Images from before taker:mode existed are told apart by their hash keys.
func TestTakerModeOf(t *testing.T) {
	for _, tc := range []struct {
		meta map[string]string
		want string
	}{
		{map[string]string{"taker:mode": "http", "taker:sha256": "x"}, "http"},
		{map[string]string{"taker:sha256": "x"}, "snap"},
		{map[string]string{"taker:sha256:request": "x"}, "http"},
		{map[string]string{"taker:sha256:response": "x"}, "http"},
		{map[string]string{"taker:sha256:transcript": "x", "taker:exec": "id"}, "exec"},
		{map[string]string{"taker:sha256:transcript": "x"}, "term"},
		{map[string]string{"taker:version": "v1"}, ""},
	} {
		if got := takerModeOf(tc.meta); got != tc.want {
			t.Errorf("takerModeOf(%v) = %q, want %q", tc.meta, got, tc.want)
		}
	}
}

// pngText reads back what pngWithMeta writes, iTXt included.
func TestPNGTextRoundTrips(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	meta := [][2]string{{"taker:version", "v1"}, {"taker:label", "Petición — línea 7"}}
	data, err := pngWithMeta(img, meta)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pngText(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range meta {
		if got[kv[0]] != kv[1] {
			t.Errorf("%s = %q, want %q", kv[0], got[kv[0]], kv[1])
		}
	}
}

// The stamp says what the frames show: an exchange for a flow of HTTP
// steps, evidence when code or a terminal is in it, made-up data for a demo.
func TestStampLine(t *testing.T) {
	http := specStep{Kind: "http"}
	for _, tc := range []struct {
		lang string
		sp   flowSpec
		want string
	}{
		{"en", flowSpec{Steps: []specStep{http, http}}, "Replay of a captured exchange"},
		{"es", flowSpec{Steps: []specStep{http}}, "Recreación de un intercambio capturado"},
		{"en", flowSpec{Steps: []specStep{http, {Kind: "term"}}}, "Replay of captured evidence"},
		{"es", flowSpec{Steps: []specStep{{Kind: "snap"}}}, "Recreación de evidencia capturada"},
		{"en", flowSpec{Demo: true, Steps: []specStep{http}}, "Demo with made-up data"},
		{"es", flowSpec{Demo: true, Steps: []specStep{http}}, "Demostración con datos inventados"},
	} {
		if got := stampLine(tc.lang, &tc.sp); got != tc.want {
			t.Errorf("%s %+v: %q, want %q", tc.lang, tc.sp.Demo, got, tc.want)
		}
	}
}
