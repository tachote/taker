package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// A voice reads the narration aloud: each beat is spoken by the machine's
// own text-to-speech (say on macOS, espeak-ng elsewhere), nothing leaves
// the machine, and the words are the report's narration, already scrubbed,
// so the voice never says what the card does not show. A beat is held
// until its line is said; the clips are mixed into the video at the times
// the beats start.

// errNoTTS is --voice asked for on a machine with no speech program.
var errNoTTS = errors.New("no text-to-speech program found")

// voiceClip is one beat's line, spoken.
type voiceClip struct {
	step, beat int
	path       string
	ms         float64 // how long the line takes to say
}

// VoiceReport says what read the narration.
type VoiceReport struct {
	Engine string `json:"engine"`
	Voice  string `json:"voice,omitempty"`
	Clips  int    `json:"clips"`
}

// ttsEngine is the speech program to use and how to call it.
type ttsEngine struct {
	name, bin string
}

func findTTS() (ttsEngine, error) {
	for _, name := range []string{"say", "espeak-ng", "espeak"} {
		if bin, err := exec.LookPath(name); err == nil {
			return ttsEngine{name, bin}, nil
		}
	}
	return ttsEngine{}, errNoTTS
}

// A line of `say -v ?`: the voice's name (which may hold spaces and
// parentheses), its locale, then a sample after "#".
var sayVoiceRe = regexp.MustCompile(`^(.+?)\s+([a-z]{2})_[A-Z]{2}\s+#`)

// pickSayVoice is the first of say's voices for lang in its own listing,
// a plain human voice before a novelty one; "" lets say use its default.
func pickSayVoice(listing, lang string) string {
	prefer := map[string][]string{
		"es": {"Mónica", "Paulina", "Flo", "Eddy", "Sandy", "Shelley", "Reed", "Rocko"},
		"en": {"Samantha", "Daniel", "Karen", "Alex", "Flo", "Eddy"},
	}
	var have []string
	for _, line := range strings.Split(listing, "\n") {
		if m := sayVoiceRe.FindStringSubmatch(line); m != nil && m[2] == lang {
			have = append(have, strings.TrimSpace(m[1]))
		}
	}
	for _, want := range prefer[lang] {
		for _, v := range have {
			if v == want || strings.HasPrefix(v, want+" (") {
				return v
			}
		}
	}
	if len(have) > 0 {
		return have[0]
	}
	return ""
}

// ttsArgs is the command that says text into out.
func ttsArgs(e ttsEngine, voice, lang, text, out string) []string {
	if e.name == "say" {
		args := []string{"-o", out, "--file-format=WAVE", "--data-format=LEI16@22050"}
		if voice != "" {
			args = append(args, "-v", voice)
		}
		return append(args, "--", text)
	}
	args := []string{"-w", out}
	switch {
	case voice != "":
		args = append(args, "-v", voice)
	case lang != "":
		args = append(args, "-v", lang)
	}
	return append(args, "--", text)
}

var voiceTagRe = regexp.MustCompile(`<(redacted|redactado)[^>]*>`)

// spokenText is a narration line as it is said: a redacted value is the
// word, not its tag.
func spokenText(s, lang string) string {
	word := "redacted"
	if lang == "es" {
		word = "redactado"
	}
	return strings.Join(strings.Fields(voiceTagRe.ReplaceAllString(s, " "+word+" ")), " ")
}

// wavMS is the length of a PCM WAV file, from its header and size.
func wavMS(path string) (float64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	if len(data) < 44 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0, fmt.Errorf("%s is not a WAV file", filepath.Base(path))
	}
	le := func(b []byte) int {
		n := 0
		for i := len(b) - 1; i >= 0; i-- {
			n = n<<8 | int(b[i])
		}
		return n
	}
	byteRate, dataLen := 0, 0
	for i := 12; i+8 <= len(data); {
		id, n := string(data[i:i+4]), le(data[i+4:i+8])
		switch id {
		case "fmt ":
			if i+20 <= len(data) {
				byteRate = le(data[i+16 : i+20])
			}
		case "data":
			dataLen = min(n, len(data)-i-8)
		}
		i += 8 + n + n%2
	}
	if byteRate <= 0 || dataLen <= 0 {
		return 0, fmt.Errorf("%s has no audio", filepath.Base(path))
	}
	return float64(dataLen) * 1000 / float64(byteRate), nil
}

// speak says every beat with words into dir and returns the clips.
func speak(e ttsEngine, voice, lang string, steps []FlowStep, dir string) ([]voiceClip, error) {
	var clips []voiceClip
	for i, st := range steps {
		for j, line := range st.Narration {
			if j < len(st.spoken) && st.spoken[j] != "" {
				line = st.spoken[j]
			}
			text := spokenText(line, lang)
			if text == "" {
				continue
			}
			out := filepath.Join(dir, fmt.Sprintf("s%02d-b%02d.wav", i, j))
			if msg, err := exec.Command(e.bin, ttsArgs(e, voice, lang, text, out)...).CombinedOutput(); err != nil {
				return nil, fmt.Errorf("%s: %s", e.name, strings.TrimSpace(string(msg)))
			}
			ms, err := wavMS(out)
			if err != nil {
				return nil, err
			}
			clips = append(clips, voiceClip{step: i, beat: j, path: out, ms: ms})
		}
	}
	return clips, nil
}

// voicePadMS is the breath after a line before the next thing happens.
const voicePadMS = 350.0

// voiceNeed is a StoryConfig.BeatNeedMS: a beat lasts as long as its line.
func voiceNeed(clips []voiceClip) func(step, beat int) float64 {
	need := map[[2]int]float64{}
	for _, c := range clips {
		need[[2]int{c.step, c.beat}] = c.ms + voicePadMS
	}
	return func(step, beat int) float64 { return need[[2]int{step, beat}] }
}

// voiceMixArgs is the ffmpeg command that lays each clip at its beat's
// start over the video and keeps the pictures as they are.
func voiceMixArgs(video string, clips []voiceClip, startMS func(c voiceClip) int, out string) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostats", "-i", video}
	var filter strings.Builder
	var mix strings.Builder
	n := 0
	for _, c := range clips {
		at := startMS(c)
		if at < 0 {
			continue
		}
		n++
		args = append(args, "-i", c.path)
		fmt.Fprintf(&filter, "[%d:a]adelay=%d:all=1[a%d];", n, at, n)
		fmt.Fprintf(&mix, "[a%d]", n)
	}
	fmt.Fprintf(&filter, "%samix=inputs=%d:normalize=0:dropout_transition=0[a]", mix.String(), n)
	codec := []string{"-c:a", "libopus", "-b:a", "64k"}
	if isMP4(out) {
		codec = []string{"-c:a", "aac", "-b:a", "96k", "-movflags", "+faststart"}
	}
	args = append(args, "-filter_complex", filter.String(), "-map", "0:v", "-map", "[a]", "-map_metadata", "0", "-c:v", "copy")
	args = append(args, codec...)
	return append(args, "-y", out)
}

// mixVoice writes the clips into the video at path, in place.
func mixVoice(path string, clips []voiceClip, steps []FlowStep) error {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errNoFFmpeg
	}
	start := func(c voiceClip) int {
		if c.step >= len(steps) || steps[c.step].Resolve == nil || c.beat >= len(steps[c.step].Resolve.Beats) {
			return -1
		}
		return steps[c.step].Resolve.Beats[c.beat].StartMS
	}
	tmp := filepath.Join(filepath.Dir(path), ".taker-voice-"+filepath.Base(path))
	defer os.Remove(tmp)
	if out, err := exec.Command(bin, voiceMixArgs(path, clips, start, tmp)...).CombinedOutput(); err != nil {
		return fmt.Errorf("ffmpeg (voice): %s", lastLine(string(out)))
	}
	return os.Rename(tmp, path)
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// prepareVoice says the narration before the flow is played, so each beat
// can wait for its line. It returns the clips, where they are (to remove)
// and what read them.
func prepareVoice(cmd *FlowCmd, lang string, steps []FlowStep) ([]voiceClip, string, *VoiceReport, error) {
	e, err := findTTS()
	if err != nil {
		return nil, "", nil, err
	}
	voice := cmd.Voice
	if voice == "auto" {
		voice = ""
		if e.name == "say" {
			if out, err := exec.Command(e.bin, "-v", "?").Output(); err == nil {
				voice = pickSayVoice(string(out), lang)
			}
		}
	}
	dir, err := os.MkdirTemp("", "taker-voice-")
	if err != nil {
		return nil, "", nil, err
	}
	clips, err := speak(e, voice, lang, steps, dir)
	if err != nil {
		os.RemoveAll(dir)
		return nil, "", nil, err
	}
	return clips, dir, &VoiceReport{Engine: e.name, Voice: voice, Clips: len(clips)}, nil
}
