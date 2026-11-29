package main

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/tachote/taker/render"
)

// checkTrace checks a step's trace stops: only a code step has lines to
// stop at, a stop's line is one the render shows, a stop is not tied to a
// moment (it plays once the code is shown), and a stop's pin is on its line.
func checkTrace(st *specStep, ss *render.StoryStep) error {
	stops := 0
	for j, fx := range st.SayFX {
		if fx.Line <= 0 {
			continue
		}
		stops++
		at := fmt.Sprintf("%s.say[%d]", st.at, j)
		switch {
		case st.Kind != "snap":
			return fmt.Errorf("%s.line: a trace steps through code; only a snap step has source lines to stop at", at)
		case j < len(st.SayAt) && st.SayAt[j] != "":
			return fmt.Errorf("%s.at: a trace stop plays once the code is shown, in turn; drop \"at\"", at)
		case ss.Geo == nil:
			continue
		case !ss.Geo.ShowsLine(fx.Line):
			return fmt.Errorf("%s.line: line %d is not in the snap, which shows lines %s; widen \"lines\" or \"context\"", at, fx.Line, ss.Geo.TraceLines())
		}
		if p := ss.BeatFX[j].Pin; p > 0 {
			m := ss.Geo.Marks[ss.Geo.Pinnable()[p-1]].Rect
			on := false
			for _, r := range ss.Geo.Rows {
				if !r.Gap && r.Line == fx.Line && r.Rect.Overlaps(m) {
					on = true
				}
			}
			if !on {
				return fmt.Errorf("%s.pin: the pinned mark is not on line %d, where the stop is; pin a mark of that line or drop \"pin\"", at, fx.Line)
			}
		}
	}
	if stops == 0 && st.Watch != "" {
		return fmt.Errorf("%s.watch: places the watch values of trace stops, and the step has none; add \"line\" and \"vars\" to its beats", st.at)
	}
	if stops == 0 && len(st.Taint) > 0 {
		return fmt.Errorf("%s.taint: colours the watch values of trace stops, and the step has none; add \"line\" and \"vars\" to its beats", st.at)
	}
	return nil
}

// traceVars is each beat's watch values, scrubbed by scrub, with the
// step's taint found in them (in their scrubbed form).
func traceVars(st *specStep, scrub func(string) string) [][]render.TraceVar {
	if len(st.SayVars) == 0 {
		return nil
	}
	var taints []string
	for _, t := range st.Taint {
		if t = scrub(t); t != "" {
			taints = append(taints, t)
		}
	}
	out := make([][]render.TraceVar, len(st.SayVars))
	for j, vs := range st.SayVars {
		for _, v := range vs {
			name, value, _ := strings.Cut(v, "=")
			tv := render.TraceVar{Name: strings.TrimSpace(name), Value: scrub(strings.TrimSpace(value))}
			for _, t := range taints {
				for from := 0; ; {
					k := strings.Index(tv.Value[from:], t)
					if k < 0 {
						break
					}
					a := utf8.RuneCountInString(tv.Value[:from+k])
					tv.Taint = append(tv.Taint, [2]int{a, a + utf8.RuneCountInString(t)})
					from += k + len(t)
				}
			}
			out[j] = append(out[j], tv)
		}
	}
	return out
}
