package render

import (
	"math"
	"unicode/utf8"
)

// BeatPace is how long one beat of narration takes, in ms from the start
// of its step: the time to type it, the time held to read it, and whether
// the step waits for it (a phase stretched past its own animation).
type BeatPace struct {
	Beat            int
	TypedMS, ReadMS int
	StartMS, EndMS  int
	ExtendsStep     bool
	ExtendsByMS     int
	Chars, Lines    int
}

// StepPace is a step's beats and its length, in ms of step time.
type StepPace struct {
	DurMS int
	Beats []BeatPace
}

// PaceStory is the narration's timing, step by step, without drawing a
// frame. It reads the plan the renderer plays, so its numbers are the
// video's: the typing rate and the read hold come from beatMS and narrAt,
// the beat spans and the stretch from the phases plan builds.
func PaceStory(cfg *StoryConfig) ([]StepPace, error) {
	c := *cfg
	c.Warn, c.Keyframes = nil, false
	s, err := newStory(&c)
	if err != nil {
		return nil, err
	}
	out := make([]StepPace, len(s.steps))
	for i, st := range s.steps {
		sp := StepPace{DurMS: int(math.Round(st.dur))}
		for k, ph := range st.phases {
			b := ph.beat
			if b < 0 {
				continue
			}
			// The beat's span: its phase up to the next that starts a beat,
			// or the hold.
			end, padded := ph.start+ph.dur, 0.0
			for j := k; j < len(st.phases); j++ {
				q := st.phases[j]
				if j > k && (q.beat >= 0 || q.name == "hold") {
					break
				}
				end = q.start + q.dur
				padded += q.dur - math.Max(q.anim, s.tick)
			}
			// A beat leaves the card when its stage ends.
			_, stageEnd := st.stageSpan(st.beatStage[b])
			end = math.Min(end, stageEnd)
			typed := st.typedMS(b, s.speed)
			need := beatMS(st.Beats[b], s.speed)
			bp := BeatPace{Beat: b, TypedMS: int(math.Round(typed)), ReadMS: int(math.Round(math.Max(0, need-typed))),
				StartMS: int(math.Round(ph.start)), EndMS: int(math.Round(end)),
				ExtendsStep: padded >= 0.5, ExtendsByMS: int(math.Round(math.Max(0, padded)))}
			for _, l := range st.narr[b] {
				bp.Chars += utf8.RuneCountInString(l)
			}
			bp.Lines = len(st.narr[b])
			sp.Beats = append(sp.Beats, bp)
		}
		out[i] = sp
	}
	return out, nil
}

// typedMS is when beat b, as narrAt types it, shows its last character:
// found on narrAt itself, so a change to the typing rate shows here too.
func (st *storyStep) typedMS(b int, speed float64) float64 {
	at := st.beatAt[b]
	if math.IsInf(at, 1) {
		return 0
	}
	total := 0
	for _, l := range st.narr[b] {
		total += utf8.RuneCountInString(l)
	}
	lo, hi := 0.0, 1.0
	done := func(t float64) bool {
		ns := st.narrAt(at+t, speed)
		return ns.beat != b || ns.chars >= total
	}
	for !done(hi) && hi < 1e7 {
		hi *= 2
	}
	for hi-lo > 0.5 {
		mid := (lo + hi) / 2
		if done(mid) {
			hi = mid
		} else {
			lo = mid
		}
	}
	return hi
}
