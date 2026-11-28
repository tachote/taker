package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tachote/taker/render"
)

// narrationIssues refuses a flow whose narration does not fit, naming
// every beat that overflows with its budget: how many characters fit in
// the card's lines at this width, how many it has, and where to split it
// (a sentence end, else a comma, else a space). The budget comes from
// render.LayoutStory itself, probed with one beat at a time, so it is the
// renderer's wrap at the canvas width the other steps set.
func narrationIssues(rep *reporter, steps []render.StoryStep, beatAt func(i, j int) string) int {
	var issues []SpecIssue
	for i := range steps {
		for j, text := range steps[i].Beats {
			fits := func(s string) (bool, *render.NarrationError) {
				_, err := render.LayoutStory(probeBeat(steps, i, j, s))
				var ne *render.NarrationError
				if errors.As(err, &ne) {
					return false, ne
				}
				return err == nil, nil
			}
			ok, ne := fits(text)
			if ok || ne == nil {
				continue
			}
			where := "the narration card"
			if ne.Callout {
				where = "a callout"
			}
			runes := []rune(text)
			// The longest prefix that fits: a wrap only grows with the text.
			lo, hi := 0, len(runes)
			for lo < hi {
				mid := (lo + hi + 1) / 2
				if f, _ := fits(string(runes[:mid])); f {
					lo = mid
				} else {
					hi = mid - 1
				}
			}
			is := SpecIssue{Path: beatAt(i, j),
				Message: fmt.Sprintf("wraps to %d lines in %s, past %d; about %d characters fit in %d lines at this width, got %d",
					ne.Lines, where, ne.Max, lo, ne.Max, len(runes))}
			if head := splitPoint(rep, string(runes[:lo]), text); head != "" {
				is.Help = fmt.Sprintf("split after '%s' into a second beat: \"say\": [\"first beat\", \"second beat\"], one short beat per moment", tailWords(rep.scrub(unbox(head)), 6))
			} else {
				is.Help = `give "say" a list: ["first beat", "second beat"], one short beat per moment`
			}
			issues = append(issues, is)
		}
	}
	if len(issues) == 0 {
		return rep.fail(exitUsage, kindUsage, "the narration does not fit; split it into beats")
	}
	return failIssues(rep, exitUsage, issues)
}

// probeBeat is the steps with one beat, s, in place of all narration: the
// canvas width (the widest step, the stage chips) stays what it is.
func probeBeat(steps []render.StoryStep, i, j int, s string) []render.StoryStep {
	out := slices.Clone(steps)
	for k := range out {
		out[k].Beats, out[k].BeatAt, out[k].BeatFX = nil, nil, nil
	}
	out[i].Beats = []string{s}
	if j < len(steps[i].BeatFX) {
		out[i].BeatFX = []render.BeatFX{steps[i].BeatFX[j]}
	}
	return out
}

// splitPoint is the head of text to keep in the first beat: within fit
// (the prefix that fits), ending at the last sentence end, else comma,
// else space. A split that would cut a redacted value in two is skipped:
// no box hides a value told in two beats.
func splitPoint(rep *reporter, fit, text string) string {
	for _, seps := range [][]string{{". ", "! ", "? ", ": ", "; "}, {", "}, {" "}} {
		best := -1
		for _, sep := range seps {
			for k := 0; ; {
				idx := strings.Index(fit[k:], sep)
				if idx < 0 {
					break
				}
				end := k + idx + len(strings.TrimRight(sep, " "))
				if end > len(fit)/3 && !rep.splitSecret(func(s string) string { return s }, text[:end], text[end:]) {
					best = max(best, end)
				}
				k += idx + 1
			}
		}
		if best > 0 {
			return strings.TrimSpace(text[:best])
		}
	}
	return ""
}

// tailWords is the last n words of s, after an ellipsis when cut.
func tailWords(s string, n int) string {
	w := strings.Fields(s)
	if len(w) <= n {
		return strings.Join(w, " ")
	}
	out := strings.Join(w[len(w)-n:], " ")
	if utf8.RuneCountInString(out) > 60 {
		r := []rune(out)
		out = string(r[len(r)-60:])
	}
	return "..." + out
}

// unbox spells each redaction box of narration (a run of RedactRune) as
// the reports do.
func unbox(s string) string {
	var b strings.Builder
	prev := false
	for _, r := range s {
		if r == render.RedactRune {
			if !prev {
				b.WriteString("<redacted>")
			}
			prev = true
			continue
		}
		prev = false
		b.WriteRune(r)
	}
	return b.String()
}
