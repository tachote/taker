package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// say lists a voice as "Name  locale  # sample", with one space or many
// and a name that may carry its own parentheses: the flow's language picks
// a plain voice of that language, whichever form the line has.
func TestPickSayVoice(t *testing.T) {
	listing := strings.Join([]string{
		"Albert              en_US    # Hello! My name is Albert.",
		"Eddy (Spanish (Spain)) es_ES    # ¡Hola! Me llamo Eddy.",
		"Mónica (Spanish (Spain)) es_ES    # ¡Hola! Me llamo Mónica.",
		"Samantha (English (US)) en_US    # Hello! My name is Samantha.",
		"Thomas              fr_FR    # Bonjour, je m'appelle Thomas.",
	}, "\n")
	if got := pickSayVoice(listing, "es"); got != "Mónica (Spanish (Spain))" {
		t.Errorf("es: %q", got)
	}
	if got := pickSayVoice(listing, "en"); got != "Samantha (English (US))" {
		t.Errorf("en: %q", got)
	}
	if got := pickSayVoice("Paulina             es_MX    # Hola.", "es"); got != "Paulina" {
		t.Errorf("padded listing: %q", got)
	}
	if got := pickSayVoice(listing, "de"); got != "" {
		t.Errorf("no German voice, got %q", got)
	}
}

// A line is said without its redaction tag; a WAV's length comes from its
// header; the mix lays each clip at its beat's start and copies the video.
func TestVoicePieces(t *testing.T) {
	if got := spokenText("The key  <redacted S1> is sent.", "en"); got != "The key redacted is sent." {
		t.Errorf("spoken: %q", got)
	}
	if got := spokenText("La clave <redacted S2>.", "es"); got != "La clave redactado ." {
		t.Errorf("spoken es: %q", got)
	}
	// One second of 16-bit mono at 8000 Hz.
	wav := append([]byte("RIFF\x24\x3e\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x00\x3e\x00\x00"), make([]byte, 16000)...)
	path := filepath.Join(t.TempDir(), "a.wav")
	if err := os.WriteFile(path, wav, 0o644); err != nil {
		t.Fatal(err)
	}
	if ms, err := wavMS(path); err != nil || ms < 990 || ms > 1010 {
		t.Errorf("wav length %v, %v", ms, err)
	}
	clips := []voiceClip{{step: 0, beat: 0, path: "a.wav", ms: 1000}, {step: 0, beat: 1, path: "b.wav", ms: 500}, {step: 1, beat: 0, path: "c.wav"}}
	need := voiceNeed(clips)
	if need(0, 0) != 1000+voicePadMS || need(0, 5) != 0 {
		t.Errorf("floors %v %v", need(0, 0), need(0, 5))
	}
	args := voiceMixArgs("v.webm", clips, func(c voiceClip) int {
		if c.step == 1 {
			return -1 // a beat that never played is left out
		}
		return 1500 * (c.beat + 1)
	}, "o.webm")
	joined := strings.Join(args, " ")
	for _, want := range []string{"[1:a]adelay=1500:all=1[a1];[2:a]adelay=3000:all=1[a2];[a1][a2]amix=inputs=2", "-c:v copy", "libopus"} {
		if !strings.Contains(joined, want) {
			t.Errorf("mix args lack %q: %s", want, joined)
		}
	}
	if slices.Contains(args, "c.wav") {
		t.Error("a clip with no beat is mixed in")
	}
	if !slices.Contains(voiceMixArgs("v.mp4", clips[:1], func(voiceClip) int { return 0 }, "o.mp4"), "aac") {
		t.Error("an MP4's voice is not AAC")
	}
	if got := ttsArgs(ttsEngine{name: "say"}, "Flo (Spanish (Spain))", "es", "-hola", "o.wav"); !slices.Contains(got, "--") || got[len(got)-1] != "-hola" {
		t.Errorf("say args %v: a line starting with a dash must not read as a flag", got)
	}
}

// --voice needs a video and a spec.
func TestVoiceFlagRefusals(t *testing.T) {
	dir := traceDir(t)
	writeSpec(t, dir, "flow.json", traceSpec(nil))
	code, stdout, _ := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.gif", "--voice", "auto", "--json")
	if rep := decodeReport(t, stdout); code != exitUsage || rep.Error == nil || !strings.Contains(rep.Error.Message, "--voice needs sound") {
		t.Fatalf("exit %d, %+v", code, rep.Error)
	}
}

// A beat's "speak" is what the voice says instead of its text; it is
// scrubbed like the text, and a secret in it is never said.
func TestSpeakKey(t *testing.T) {
	dir := traceDir(t)
	s := traceSpec(nil)
	say := s["steps"].([]any)[0].(obj)["say"].([]any)
	say[1].(obj)["speak"] = "customer id comes from the address"
	writeSpec(t, dir, "flow.json", s)
	data, _ := os.ReadFile(filepath.Join(dir, "flow.json"))
	sp, err := parseFlowSpec(data, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := sp.Steps[0].SaySpeak; len(got) != 5 || got[1] != "customer id comes from the address" || got[0] != "" {
		t.Fatalf("speak parsed as %q", got)
	}
	say[1].(obj)["speak"] = 7
	writeSpec(t, dir, "bad.json", s)
	code, stdout, _ := runTaker(t, dir, "flow", "--spec", "bad.json", "-o", "x.gif", "--json")
	if rep := decodeReport(t, stdout); code != exitUsage || rep.Error == nil || !strings.Contains(rep.Error.Message, "steps[0].say[1].speak: must be a string") {
		t.Fatalf("exit %d, %+v", code, rep.Error)
	}
	st := FlowStep{Narration: []string{"Written.", "Also written."}, spoken: []string{"", "Said instead."}}
	if _, err := exec.LookPath("say"); err != nil {
		t.Skip("no say on PATH")
	}
	e, _ := findTTS()
	clips, err := speak(e, "", "en", []FlowStep{st}, t.TempDir())
	if err != nil || len(clips) != 2 || clips[0].ms <= 0 {
		t.Fatalf("clips %+v, %v", clips, err)
	}
}
