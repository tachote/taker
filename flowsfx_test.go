package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The sound design follows the story's moments: the press, the answer,
// the marks, a typed command, a debugger stop and the verdict.
func TestCollectSFX(t *testing.T) {
	start := 1000
	line := 7
	steps := []FlowStep{{
		StartMS: &start, DurationMS: 5000, status: "200 OK",
		Phases: []PhaseReport{
			{Name: "send", StartMS: 1000, EndMS: 1800},
			{Name: "response", StartMS: 2200, EndMS: 2500},
			{Name: "marks", StartMS: 2600, EndMS: 2900},
			{Name: "cmd:sh", StartMS: 3000, EndMS: 5000},
		},
		Resolve: &StepResolve{Beats: []ResolvedBeat{{StartMS: 5200, EndMS: 5600, Line: &line}}},
	}}
	events := collectSFX(steps, 10000, true)
	kinds := make([]string, len(events))
	for i, ev := range events {
		kinds[i] = ev.kind
	}
	joined := strings.Join(kinds, ",")
	for _, want := range []string{"click", "whoosh", "chime", "pop", "key", "enter", "tick", "verdict"} {
		if !strings.Contains(joined, want) {
			t.Errorf("no %s in %s", want, joined)
		}
	}
	if events[0] != (sfxEvent{atMS: 1096, kind: "click"}) || events[1].kind != "whoosh" || events[1].atMS != 1240 {
		t.Fatalf("send events: %+v", events[:2])
	}
	var keys, enters, ticks, verdicts int
	for _, ev := range events {
		switch ev.kind {
		case "key":
			keys++
		case "enter":
			enters++
		case "tick":
			ticks++
		case "verdict":
			verdicts++
			if ev.atMS != 6350 {
				t.Errorf("verdict at %d", ev.atMS)
			}
		case "chime":
			if ev.status != "200 OK" {
				t.Errorf("chime status %q", ev.status)
			}
		}
	}
	if keys != 15 || enters != 1 || ticks != 1 || verdicts != 1 {
		t.Errorf("keys/enter/tick/verdict %d/%d/%d/%d", keys, enters, ticks, verdicts)
	}
	if got := collectSFX(steps, 10000, false); len(got) != len(events)-1 {
		t.Errorf("without verdict %d events, want %d", len(got), len(events)-1)
	}
}

// The synthesized track is a valid 48kHz PCM WAV with audible sound that
// stays below full scale.
func TestRenderSFXWAV(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sfx.wav")
	events := []sfxEvent{{atMS: 20, kind: "click"}, {atMS: 100, kind: "chime", status: "200 OK"}, {atMS: 350, kind: "verdict"}}
	if err := renderSFX(events, 1200, path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 44+1200*48*2 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		t.Fatalf("wav header/size %d", len(data))
	}
	if got := binary.LittleEndian.Uint32(data[24:28]); got != 48000 {
		t.Fatalf("rate %d", got)
	}
	if binary.LittleEndian.Uint16(data[22:24]) != 1 || binary.LittleEndian.Uint16(data[34:36]) != 16 {
		t.Fatal("not 16-bit mono")
	}
	peak, silent := 0, true
	for i := 44; i+2 <= len(data); i += 2 {
		v := int(int16(binary.LittleEndian.Uint16(data[i:])))
		if v < 0 {
			v = -v
		}
		if v > peak {
			peak = v
		}
		if v > 100 {
			silent = false
		}
	}
	if silent || peak == 0 {
		t.Error("sfx wav is silent")
	}
	if peak >= 32767 {
		t.Errorf("sfx wav clips at %d", peak)
	}
}

// --sfx is sound, so a GIF refuses it before rendering.
func TestSFXFlagRefusal(t *testing.T) {
	dir := traceDir(t)
	writeSpec(t, dir, "flow.json", traceSpec(nil))
	code, stdout, _ := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "poc.gif", "--sfx", "--json")
	if rep := decodeReport(t, stdout); code != exitUsage || rep.Error == nil || !strings.Contains(rep.Error.Message, "--sfx needs sound") {
		t.Fatalf("exit %d, %+v", code, rep.Error)
	}
}

// The mux is one pass: copied video, ffmetadata chapters, sound effects,
// and audio padded to the video's length.
func TestMuxVideoArgs(t *testing.T) {
	args := muxVideoArgs("v.mp4", "sfx.wav", "chapters.txt", "out.mp4", 9000)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-f ffmetadata -i chapters.txt",
		"[2:a]aresample=48000,alimiter=limit=0.95,apad=whole_dur=9.000[a]",
		"-map 0:v -c:v copy -map_metadata 0 -map_chapters 1 -map [a]",
		"-c:a aac -b:a 128k -ar 48000",
		"-movflags +faststart",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("mux args lack %q:\n%s", want, joined)
		}
	}
	args = muxVideoArgs("v.webm", "sfx.wav", "", "out.webm", 2500)
	joined = strings.Join(args, " ")
	if !strings.Contains(joined, "[1:a]aresample=48000,alimiter=limit=0.95,apad=whole_dur=2.500[a]") || !strings.Contains(joined, "libopus") {
		t.Errorf("sfx-only mux: %s", joined)
	}
	args = muxVideoArgs("v.mp4", "", "chapters.txt", "out.mp4", 2500)
	joined = strings.Join(args, " ")
	if strings.Contains(joined, "-filter_complex") || !strings.Contains(joined, "-map_chapters 1") || !strings.Contains(joined, "+faststart") {
		t.Errorf("chapters-only mux: %s", joined)
	}
}
