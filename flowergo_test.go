package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A dry run's report says where each beat's time goes, on the same
// timeline as the steps' phases, and adds up to the pass.
func TestFlowDryRunPacing(t *testing.T) {
	dir := specDir(t)
	writeSpec(t, dir, "s.json", goodSpec())
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "s.json", "-o", "o.gif", "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	p := rep.Pacing
	if p == nil || len(p.Steps) != 3 {
		t.Fatalf("pacing = %+v", p)
	}
	if p.TotalMS != rep.DurationMS {
		t.Errorf("total %d, duration %d", p.TotalMS, rep.DurationMS)
	}
	for i, sp := range p.Steps {
		st := rep.Steps[i]
		if sp.StartMS != *st.StartMS || sp.EndMS != *st.StartMS+st.DurationMS {
			t.Errorf("step %d at %d-%d, report %d+%d", i, sp.StartMS, sp.EndMS, *st.StartMS, st.DurationMS)
		}
		if len(sp.Beats) != len(st.Narration) {
			t.Errorf("step %d: %d beats paced, %d said", i, len(sp.Beats), len(st.Narration))
		}
		for _, b := range sp.Beats {
			if b.TypedMS <= 0 || b.ReadMS <= 0 || b.StartMS < sp.StartMS || b.EndMS > sp.EndMS || b.EndMS <= b.StartMS {
				t.Errorf("step %d beat %+v", i, b)
			}
			at := slices.IndexFunc(st.Phases, func(ph PhaseReport) bool { return ph.Beat == b.Beat-1 })
			if at < 0 || st.Phases[at].StartMS != b.StartMS || st.Phases[at].Stage != b.Stage {
				t.Errorf("step %d beat %d starts at %d stage %d, phases %+v", i, b.Beat, b.StartMS, b.Stage, st.Phases)
			}
			if !strings.HasPrefix(b.At, "steps[") {
				t.Errorf("beat path %q", b.At)
			}
		}
	}
	if strings.Contains(stdout, specSecret) {
		t.Error("the report carries the secret")
	}

	// A render keeps the report as it was: pacing is a dry run's.
	code, stdout, _ = runTaker(t, dir, "flow", "--spec", "s.json", "-o", "o.gif", "--json")
	if code != 0 || decodeReport(t, stdout).Pacing != nil {
		t.Errorf("exit %d; a render reports pacing", code)
	}
}

// target_s warns when one pass is longer, naming the longest beats; an
// outro with no impact line and an http step without elapsed_ms are noted.
func TestFlowErgoWarnings(t *testing.T) {
	dir := specDir(t)
	s := goodSpec()
	s["target_s"] = 2
	s["outro"] = true
	steps := s["steps"].([]any)
	delete(steps[0].(obj), "elapsed_ms")
	writeSpec(t, dir, "s.json", s)
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "s.json", "-o", "o.gif", "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	has := func(list []string, sub string) bool {
		return slices.ContainsFunc(list, func(w string) bool { return strings.Contains(w, sub) })
	}
	if !has(rep.Warnings, "past target_s 2 s; the longest beats: steps[") {
		t.Errorf("warnings = %q", rep.Warnings)
	}
	if !has(rep.Warnings, `outro: no step gives "impact"`) {
		t.Errorf("warnings = %q", rep.Warnings)
	}
	if !has(rep.Notes, "steps[0].elapsed_ms: not given") || !strings.Contains(stderr, "taker: note: steps[0].elapsed_ms") {
		t.Errorf("notes = %q\n%s", rep.Notes, stderr)
	}
	if rep.Pacing == nil || rep.Pacing.TargetS != 2 {
		t.Errorf("pacing = %+v", rep.Pacing)
	}

	for _, bad := range []any{0, "40", 900} {
		s["target_s"] = bad
		writeSpec(t, dir, "s.json", s)
		if code, _, _ := runTaker(t, dir, "flow", "--spec", "s.json", "-o", "o.gif", "--dry-run", "--json"); code != exitUsage {
			t.Errorf("target_s %v: exit %d", bad, code)
		}
	}
}

// The upload plan puts the WebM in ANIMATION and one keyframe per stage in
// EVIDENCE1.., each with a caption a form takes and a command a shell runs
// as is; a GIF is named as what it cannot be.
func TestFlowUploadPlan(t *testing.T) {
	dir := specDir(t)
	s := goodSpec()
	s["intro"], s["outro"] = true, obj{"verdict": "Impact: «admin» … `now`"}
	steps := s["steps"].([]any)
	steps[0].(obj)["labels"] = []any{"Request", "Response"}
	delete(steps[0].(obj), "label")
	steps[1].(obj)["say"] = "Alice's scope is copied as asked… «verbatim»."
	writeSpec(t, dir, "s.json", s)
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "s.json", "-o", "o.gif", "--keyframes", "kf", "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	plan := rep.UploadPlan
	want := []string{"ANIMATION", "EVIDENCE1", "EVIDENCE2", "EVIDENCE3", "EVIDENCE4"}
	if len(plan) != len(want) {
		t.Fatalf("plan = %+v", plan)
	}
	for i, u := range plan {
		if u.Slot != want[i] {
			t.Errorf("slot %d = %s", i, u.Slot)
		}
		if strings.ContainsAny(u.Description, "«»…`") || strings.Contains(u.Description, specSecret) || len([]rune(u.Description)) > 500 || u.Description == "" {
			t.Errorf("%s description %q", u.Slot, u.Description)
		}
		if !strings.HasPrefix(u.Command, "fluidattacks-cli evidence-upload <finding-id> --slot "+u.Slot+" --file '") {
			t.Errorf("command %q", u.Command)
		}
		if strings.Contains(u.Path, "intro") || strings.Contains(u.Path, "outro") {
			t.Errorf("%s takes a card: %s", u.Slot, u.Path)
		}
	}
	if !strings.HasSuffix(plan[0].Path, "o.webm") || !strings.Contains(plan[0].Note, "a GIF cannot be uploaded") ||
		!strings.Contains(plan[0].Note, "taker flow --spec 's.json' -o '") {
		t.Errorf("ANIMATION = %+v", plan[0])
	}
	if !strings.Contains(plan[0].Description, "[redactado S1]") {
		t.Errorf("the WebM's caption should spell the box out: %q", plan[0].Description)
	}
	// One keyframe per stage, the last that stage shows, captioned with
	// that stage's beats only.
	if filepath.Base(plan[1].Path) != "paso1-request.png" || filepath.Base(plan[2].Path) != "paso2-response.png" {
		t.Errorf("stage keyframes %s %s", plan[1].Path, plan[2].Path)
	}
	if !strings.HasPrefix(plan[2].Description, "Paso 2 Response (200 OK): The server answers") {
		t.Errorf("EVIDENCE2 = %q", plan[2].Description)
	}
	if !strings.Contains(plan[3].Command, `--description 'Paso 3 Code: Alice'\''s scope is copied as asked... "verbatim".'`) {
		t.Errorf("EVIDENCE3 command %q", plan[3].Command)
	}
	// Every keyframe caption is the WebM description's own words for that
	// stage: same numbering, same boxes, same mark citations.
	for _, u := range plan[1:] {
		if strings.ContainsAny(u.Description, "<>") || !strings.Contains(plan[0].Description, u.Description) {
			t.Errorf("%s caption %q is not part of the WebM's %q", u.Slot, u.Description, plan[0].Description)
		}
	}
}

// A spec run without -o writes the spec's name next to it: a WebM when
// ffmpeg is on PATH, else a GIF with a note that the slot takes WebM.
func TestFlowSpecDefaultOutput(t *testing.T) {
	dir := specDir(t)
	s := goodSpec()
	for _, st := range s["steps"].([]any) {
		m := st.(obj)
		for _, k := range []string{"request", "response", "file"} {
			if v, ok := m[k].(string); ok {
				m[k] = "../" + v
			}
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeSpec(t, dir, "sub/poc.json", s)
	code, stdout, stderr := runTakerEnv(t, dir, t.TempDir(), "flow", "--spec", "sub/poc.json", "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	rep := decodeReport(t, stdout)
	if rep.Output != filepath.Join("sub", "poc.gif") || rep.Format != "gif" {
		t.Errorf("output %q format %q", rep.Output, rep.Format)
	}
	if !slices.ContainsFunc(rep.Notes, func(n string) bool { return strings.Contains(n, "takes WebM, not GIF") }) {
		t.Errorf("notes = %q", rep.Notes)
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg on PATH")
	}
	code, stdout, stderr = runTaker(t, dir, "flow", "--spec", "sub/poc.json", "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	if rep := decodeReport(t, stdout); rep.Output != filepath.Join("sub", "poc.webm") || len(rep.Notes) != 0 {
		t.Errorf("output %q notes %q", rep.Output, rep.Notes)
	}
}
