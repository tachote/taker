package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// The upload plan maps what a flow wrote onto Integrates' evidence slots,
// with the fluidattacks-cli command for each:
//
//   - ANIMATION takes the WebM. A GIF cannot be uploaded (the platform
//     takes PNG and WebM), so for a GIF the entry names the WebM to render
//     first and says so.
//   - EVIDENCE1..5 take the stage keyframes in band order, one per stage:
//     the last keyframe that stage shows, its caption that stage's beats.
//     The intro and outro cards are left out (a keyframe with a card set,
//     or named intro.png / outro.png).
//
// The plan reads the keyframe list's data — each keyframe's step and beat,
// and the stage that beat plays in from the step's phases — never file
// names, so it holds whether keyframes are one per beat (step2-beat1.png)
// or one per stage (paso1-peticion.png): with one per stage the "last
// keyframe of the stage" is that one. A keyframe whose beat is 0 (a step
// without narration) belongs to the stage the step ends in.
//
// <finding-id> stays a literal placeholder: taker does not know it.

// UploadSlot is one evidence slot to fill.
type UploadSlot struct {
	Slot        string `json:"slot"`
	Path        string `json:"path"`
	Description string `json:"description"`
	Command     string `json:"command"`
	Note        string `json:"note,omitempty"`
}

const (
	uploadMaxEvidence = 5
	uploadMaxRunes    = 500
)

// uploadPlan builds the plan from the report the run has filled.
func uploadPlan(cmd *FlowCmd, rep *reporter, o *flowOpts) []UploadSlot {
	var plan []UploadSlot
	out := cmd.Output
	anim := UploadSlot{Slot: "ANIMATION", Path: out, Description: uploadText(rep.scrub(rep.rep.Description), o.lang)}
	if !isWebM(out) {
		anim.Path = strings.TrimSuffix(out, filepath.Ext(out)) + ".webm"
		again := "taker flow ... -o " + singleQuote(anim.Path)
		if cmd.Spec != "" {
			again = "taker flow --spec " + singleQuote(cmd.Spec) + " -o " + singleQuote(anim.Path)
		}
		anim.Note = fmt.Sprintf("a GIF cannot be uploaded: evidence slots take PNG and WebM; render the WebM first with %s", again)
	}
	if abs, err := filepath.Abs(anim.Path); err == nil {
		anim.Path = abs
	}
	plan = append(plan, anim)

	labels := stageLabels(rep.rep.Steps)
	word := "Paso"
	if o.lang != "es" {
		word = "Step"
	}
	last := map[int]int{} // stage (1-based) -> index into Keyframes
	for i, k := range rep.rep.Keyframes {
		base := strings.ToLower(filepath.Base(k.Path))
		if k.Card != "" || base == "intro.png" || base == "outro.png" || k.Step < 1 || k.Step > len(rep.rep.Steps) {
			continue
		}
		stage := keyframeStage(rep.rep.Steps[k.Step-1], k.Beat)
		if stage < 1 {
			continue
		}
		last[stage] = i
	}
	beats := stageBeats(rep.rep.Steps)
	n := 0
	for stage := 1; stage <= len(labels) && n < uploadMaxEvidence; stage++ {
		i, ok := last[stage]
		if !ok {
			continue
		}
		n++
		text := fmt.Sprintf("%s %d %s", word, stage, strings.TrimSpace(labels[stage-1]))
		if b := beats[stage]; len(b) > 0 {
			text += ": " + strings.Join(b, " ")
		}
		plan = append(plan, UploadSlot{Slot: fmt.Sprintf("EVIDENCE%d", n), Path: rep.rep.Keyframes[i].Path,
			Description: uploadText(rep.scrub(sentence(text)), o.lang)})
	}
	for i := range plan {
		p := &plan[i]
		p.Path = rep.scrub(p.Path)
		p.Command = fmt.Sprintf("fluidattacks-cli evidence-upload <finding-id> --slot %s --file %s --description %s",
			p.Slot, singleQuote(p.Path), singleQuote(p.Description))
	}
	return plan
}

// keyframeStage is the band stage (1-based) a keyframe of step st shows:
// the stage its beat starts in, or the stage the step ends in.
func keyframeStage(st FlowStep, beat int) int {
	stage := 0
	for _, ph := range st.Phases {
		if beat >= 1 && ph.Beat == beat-1 {
			return ph.Stage
		}
		stage = max(stage, ph.Stage)
	}
	return stage
}

// stageLabels is every stage of the band, in order.
func stageLabels(steps []FlowStep) []string {
	var out []string
	for _, st := range steps {
		if len(st.Labels) > 0 {
			out = append(out, st.Labels...)
		} else {
			out = append(out, st.Label)
		}
	}
	return out
}

// stageBeats is each stage's narration (1-based), each beat a sentence. A
// beat goes with the stage its phase starts in, as in flowDescription.
func stageBeats(steps []FlowStep) map[int][]string {
	out := map[int][]string{}
	first := 0
	for _, st := range steps {
		n := max(1, len(st.Labels))
		at := make([]int, len(st.Narration))
		for _, ph := range st.Phases {
			if ph.Beat >= 0 && ph.Beat < len(at) && ph.Stage > 0 {
				at[ph.Beat] = min(max(ph.Stage-1-first, 0), n-1)
			}
		}
		for j, b := range st.Narration {
			s := first + at[j] + 1
			out[s] = append(out[s], sentence(b))
		}
		first += n
	}
	return out
}

// uploadText is a caption an upload form takes: plain ASCII separators,
// none of the characters forms refuse (guillemets, the ellipsis,
// backticks), one line, at most 500 characters cut at a word.
func uploadText(s, lang string) string {
	box := "[redacted]"
	if lang == "es" {
		box = "[redactado]"
	}
	to := " to "
	if lang == "es" {
		to = " a "
	}
	s = strings.NewReplacer("<redacted>", box, "…", "...", "«", "\"", "»", "\"", "`", "'", "\n", " ", "\r", " ", "\t", " ",
		"–", "-", "—", "-", " → ", to, "→", to, " ← ", to, "←", to, " ⇒ ", to, "⇒", to,
		"“", "\"", "”", "\"", "‘", "'", "’", "'", "·", "-").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > uploadMaxRunes {
		cut := string([]rune(s)[:uploadMaxRunes-3])
		if i := strings.LastIndexByte(cut, ' '); i > uploadMaxRunes/2 {
			cut = cut[:i]
		}
		s = strings.TrimRight(cut, " ,;:.") + "..."
	}
	return s
}

// singleQuote is s as one single-quoted shell word.
func singleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
