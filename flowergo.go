package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tachote/taker/render"
)

// What an agent driving taker flow needs after a render, beyond the video:
// how the time is spent (the pacing), whether one pass is too long for an
// evidence video, the cards and chips that will look empty, and the upload
// commands for the evidence slots (flowplan.go). All of it is text built
// from the spec and the inputs, so all of it goes through the reporter's
// scrub, here and again at emit (scrubErgo).

// storyAdviseMS is the length past which an evidence video loses its
// reader, below the 60 s storyWarnMS warns at.
const storyAdviseMS = 45_000

// FlowPacing is how one pass spends its time: per step and per beat, from
// the plan the renderer plays (render.PaceStory), in ms from the start.
type FlowPacing struct {
	TotalMS int          `json:"total_ms"`
	TargetS float64      `json:"target_s,omitempty"`
	IntroMS int          `json:"intro_ms"` // before step 1: the intro card and its transition
	OutroMS int          `json:"outro_ms"` // after the last step: the outro card, the loop back
	Steps   []StepPacing `json:"steps"`
}

// StepPacing is one step's share.
type StepPacing struct {
	Step    int          `json:"step"` // 1-based
	StartMS int          `json:"start_ms"`
	EndMS   int          `json:"end_ms"`
	Beats   []BeatPacing `json:"beats,omitempty"`
}

// BeatPacing is one beat: typed at the narrator's rate, then held to be
// read. extends_step says the step waits for it (a moment held past its
// own animation, by extends_ms).
type BeatPacing struct {
	At          string `json:"at"` // the spec path of the beat
	Beat        int    `json:"beat"`
	Stage       int    `json:"stage"`
	Chars       int    `json:"chars"`
	Lines       int    `json:"lines"`
	TypedMS     int    `json:"typed_ms"`
	ReadMS      int    `json:"read_ms"`
	StartMS     int    `json:"start_ms"`
	EndMS       int    `json:"end_ms"`
	ExtendsStep bool   `json:"extends_step"`
	ExtendsMS   int    `json:"extends_ms,omitempty"`
}

// flowPacing places the renderer's per-step pacing on the timeline the
// render reported.
func flowPacing(cfg *render.StoryConfig, timing []render.StepTiming, duration int, beatAt func(i, j int) string) (*FlowPacing, error) {
	steps, err := render.PaceStory(cfg)
	if err != nil {
		return nil, err
	}
	p := &FlowPacing{TotalMS: duration}
	if len(timing) > 0 {
		p.IntroMS = timing[0].StartMS
		p.OutroMS = max(0, duration-timing[len(timing)-1].EndMS)
	}
	for i, sp := range steps {
		if i >= len(timing) {
			break
		}
		t := timing[i]
		sp2 := StepPacing{Step: i + 1, StartMS: t.StartMS, EndMS: t.EndMS}
		for _, b := range sp.Beats {
			stage := 0
			for _, ph := range t.Phases {
				if ph.Beat == b.Beat {
					stage = ph.Stage + 1
				}
			}
			sp2.Beats = append(sp2.Beats, BeatPacing{
				At: beatAt(i, b.Beat), Beat: b.Beat + 1, Stage: stage, Chars: b.Chars, Lines: b.Lines,
				TypedMS: b.TypedMS, ReadMS: b.ReadMS,
				StartMS: t.StartMS + b.StartMS, EndMS: t.StartMS + b.EndMS,
				ExtendsStep: b.ExtendsStep, ExtendsMS: b.ExtendsByMS,
			})
		}
		p.Steps = append(p.Steps, sp2)
	}
	return p, nil
}

// longestBeats names the beats that take the most time, longest first.
func (p *FlowPacing) longestBeats(n int) string {
	var all []BeatPacing
	for _, s := range p.Steps {
		all = append(all, s.Beats...)
	}
	slices.SortStableFunc(all, func(a, b BeatPacing) int { return (b.EndMS - b.StartMS) - (a.EndMS - a.StartMS) })
	var parts []string
	for _, b := range all[:min(n, len(all))] {
		parts = append(parts, fmt.Sprintf("%s %.1f s", b.At, float64(b.EndMS-b.StartMS)/1000))
	}
	return strings.Join(parts, ", ")
}

// flowErgo runs after a render: the pacing (kept in a dry run's report),
// the length warnings, and the upload plan.
func flowErgo(cmd *FlowCmd, rep *reporter, o *flowOpts, cfg *render.StoryConfig, timing []render.StepTiming,
	duration int, beatAt func(i, j int) string) {
	pace, err := flowPacing(cfg, timing, duration, beatAt)
	if err != nil {
		pace = nil
	}
	if pace != nil {
		pace.TargetS = o.targetS
		if cmd.DryRun {
			rep.rep.Pacing = pace
		}
	}
	longest := ""
	if pace != nil {
		if l := pace.longestBeats(3); l != "" {
			longest = "; the longest beats: " + l
		}
	}
	secs := float64(duration) / 1000
	switch {
	case o.targetS > 0 && secs > o.targetS:
		rep.warn("one pass lasts %.1f s, past target_s %g s%s", secs, o.targetS, longest)
	case duration > storyAdviseMS && duration <= storyWarnMS:
		rep.warn("one pass lasts %.1f s, past the %d s an evidence video should stay under%s", secs, storyAdviseMS/1000, longest)
	}
	if o.outro != nil && !slices.ContainsFunc(o.outro.Stages, func(s render.CardStage) bool { return strings.TrimSpace(s.Impact) != "" }) {
		rep.warn("outro: no step gives \"impact\", so the recap lists the stages without what each proves; add \"impact\": \"...\" to the steps that matter")
	}
	rep.rep.UploadPlan = uploadPlan(cmd, rep, o)
}

// infof records a note: a line that does not change how the video reads
// but says what it could show.
func (r *reporter) infof(format string, args ...any) {
	msg := r.scrub(fmt.Sprintf(format, args...))
	r.note("note: %s", msg)
	r.rep.Notes = append(r.rep.Notes, msg)
}

// elapsedNote says where a missing elapsed_ms would show: the status chip
// of an http step that plays one.
func elapsedNote(rep *reporter, st *specStep, ss *render.StoryStep) {
	if st.Kind != "http" || st.ElapsedMS >= 0 || ss.Animate == render.AnimNone || !ss.StatusChip {
		return
	}
	rep.infof("%s.elapsed_ms: not given; the proxy or the HAR records the exchange's time, and the status chip would show it beside the status (\"200 · 143 ms\")", st.at)
}

// scrubErgo is scrubSecrets for the fields this file adds.
func (r *reporter) scrubErgo() {
	for i := range r.rep.Notes {
		r.rep.Notes[i] = r.scrub(r.rep.Notes[i])
	}
	if p := r.rep.Pacing; p != nil {
		for i := range p.Steps {
			for j := range p.Steps[i].Beats {
				p.Steps[i].Beats[j].At = r.scrub(p.Steps[i].Beats[j].At)
			}
		}
	}
	for i := range r.rep.UploadPlan {
		u := &r.rep.UploadPlan[i]
		u.Path, u.Description, u.Command, u.Note = r.scrub(u.Path), r.scrub(u.Description), r.scrub(u.Command), r.scrub(u.Note)
	}
	if e := r.rep.Error; e != nil {
		for i := range e.Issues {
			is := &e.Issues[i]
			is.Path, is.Message, is.Help = r.scrub(is.Path), r.scrub(is.Message), r.scrub(is.Help)
		}
	}
}

// outputGiven is whether argv sets -o: "-o x", "-ox", "-o=x", "--output x"
// or "--output=x", before any "--".
func outputGiven(argv []string) bool {
	for _, a := range argv {
		switch {
		case a == "--":
			return false
		case a == "--output" || strings.HasPrefix(a, "--output="):
			return true
		case len(a) >= 2 && a[0] == '-' && a[1] == 'o':
			return true
		}
	}
	return false
}

// defaultSpecOutput is where a spec run without -o writes: the spec's name
// with .webm, next to it, when ffmpeg is on PATH; .gif otherwise, with a
// note that an evidence slot takes the WebM. A spec read from stdin writes
// flow.webm (or flow.gif) in the working directory.
func defaultSpecOutput(spec string, rep *reporter) string {
	base := "flow"
	dir := "."
	if spec != "-" {
		dir = filepath.Dir(spec)
		base = strings.TrimSuffix(filepath.Base(spec), filepath.Ext(spec))
	}
	if _, err := exec.LookPath("ffmpeg"); err == nil {
		return filepath.Join(dir, base+".webm")
	}
	out := filepath.Join(dir, base+".gif")
	rep.infof("no -o and no ffmpeg on PATH: writing %s; an Integrates evidence slot takes WebM, not GIF, so install ffmpeg (brew install ffmpeg, apt install ffmpeg) and run again for %s", out, filepath.Join(dir, base+".webm"))
	return out
}
