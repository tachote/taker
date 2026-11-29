package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Subtitles are the narration as a caption track: one cue per beat, timed
// as the beat plays. The words are the report's narration, already
// scrubbed, so a cue never says more than the video shows. A player loads
// the .vtt beside the video; a silent trace stop has no cue.

// subCue is one caption: when it shows and what it says.
type subCue struct {
	start, end int // ms into one pass
	text       string
}

// flowCues is every beat of every step with words, in play order.
func flowCues(steps []FlowStep) []subCue {
	var cues []subCue
	for _, st := range steps {
		if st.Resolve == nil {
			continue
		}
		for j, b := range st.Resolve.Beats {
			if j >= len(st.Narration) || strings.TrimSpace(st.Narration[j]) == "" || b.EndMS <= b.StartMS {
				continue
			}
			cues = append(cues, subCue{b.StartMS, b.EndMS, st.Narration[j]})
		}
	}
	// In the order they play: a trace stop plays after the step's other
	// beats wherever the spec lists it. A cue never runs into the next
	// (players stack overlapping cues), and one left with no time is dropped.
	slices.SortStableFunc(cues, func(a, b subCue) int { return a.start - b.start })
	out := cues[:0]
	for i, c := range cues {
		if i+1 < len(cues) && c.end > cues[i+1].start {
			c.end = cues[i+1].start
		}
		if c.end > c.start {
			out = append(out, c)
		}
	}
	return out
}

// subStamp is ms as "00:00:03.166" (WebVTT) or "00:00:03,166" (SubRip).
func subStamp(ms int, sep string) string {
	return fmt.Sprintf("%02d:%02d:%02d%s%03d", ms/3600000, ms/60000%60, ms/1000%60, sep, ms%1000)
}

// subText is a cue's text safe for both formats: one line, and none of
// the characters WebVTT reads as markup.
func subText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// renderSubs is the cues as a WebVTT file, or SubRip when srt.
func renderSubs(cues []subCue, srt bool) string {
	var b strings.Builder
	if !srt {
		b.WriteString("WEBVTT\n\n")
	}
	for i, c := range cues {
		if srt {
			fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", i+1, subStamp(c.start, ","), subStamp(c.end, ","), strings.Join(strings.Fields(c.text), " "))
			continue
		}
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", i+1, subStamp(c.start, "."), subStamp(c.end, "."), subText(c.text))
	}
	return b.String()
}

// subsPathOK checks --subtitles before anything renders.
func subsPathOK(path string) error {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".vtt", ".srt":
		return nil
	}
	return fmt.Errorf("--subtitles must end in .vtt (WebVTT) or .srt (SubRip), got %q", path)
}

// writeSubs writes the caption track and records it in the report.
func writeSubs(path string, rep *reporter, steps []FlowStep, dry bool) error {
	cues := flowCues(steps)
	if len(cues) == 0 {
		return errors.New("--subtitles: the flow has no narration to caption; give its steps \"say\"")
	}
	rep.rep.Subtitles = &SubtitlesReport{Path: path, Cues: len(cues)}
	if dry {
		return nil
	}
	data := renderSubs(cues, strings.EqualFold(filepath.Ext(path), ".srt"))
	return writeOutputFile(path, strings.ToLower(filepath.Ext(path)), rep, func(tmp string) error {
		return os.WriteFile(tmp, []byte(data), 0o644)
	})
}
