package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
	"strings"
)

const sfxRate = 48000

type sfxEvent struct {
	atMS   int
	kind   string
	status string
}

// collectSFX schedules the interface sounds at the moments the video shows.
func collectSFX(steps []FlowStep, durationMS int, hasVerdict bool) []sfxEvent {
	var events []sfxEvent
	for _, st := range steps {
		for _, ph := range st.Phases {
			switch {
			case ph.Name == "send":
				dur := max(1, ph.EndMS-ph.StartMS)
				events = append(events,
					sfxEvent{atMS: ph.StartMS + dur*12/100, kind: "click"},
					sfxEvent{atMS: ph.StartMS + dur*30/100, kind: "whoosh"})
			case ph.Name == "response":
				events = append(events, sfxEvent{atMS: ph.StartMS, kind: "chime", status: st.status})
			case ph.Name == "marks":
				events = append(events, sfxEvent{atMS: ph.StartMS, kind: "pop"})
			case strings.HasPrefix(ph.Name, "cmd:"):
				dur := ph.EndMS - ph.StartMS
				until := min(ph.StartMS+int(float64(dur)*0.55), ph.EndMS-250)
				last := 0
				n := 0
				for at := ph.StartMS + 180; at < until && n < 16; at += 62 {
					events = append(events, sfxEvent{atMS: at, kind: "key"})
					last, n = at, n+1
				}
				if n > 0 {
					events = append(events, sfxEvent{atMS: last + 62, kind: "enter"})
				}
			}
		}
		if st.Resolve != nil {
			for _, rb := range st.Resolve.Beats {
				if rb.Line != nil {
					events = append(events, sfxEvent{atMS: rb.StartMS, kind: "tick"})
				}
			}
		}
	}
	if hasVerdict && len(steps) > 0 {
		st := steps[len(steps)-1]
		end := 0
		if st.StartMS != nil {
			end = *st.StartMS + st.DurationMS
		} else {
			for _, ph := range st.Phases {
				end = max(end, ph.EndMS)
			}
		}
		at := end + 350
		if durationMS > 0 {
			at = min(at, max(0, durationMS-500))
		}
		events = append(events, sfxEvent{atMS: at, kind: "verdict"})
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].atMS < events[j].atMS })
	return events
}

func sfxAdd(buf []float64, atMS int, durMS int, fn func(t, x float64) float64) {
	start := atMS * sfxRate / 1000
	n := durMS * sfxRate / 1000
	for i := 0; i < n; i++ {
		p := start + i
		if p < 0 || p >= len(buf) {
			continue
		}
		t := float64(i) / sfxRate
		buf[p] += fn(t, float64(i)/float64(max(1, n-1)))
	}
}

func sfxDecay(t, rate float64) float64 { return math.Exp(-t * rate) }

func addClick(buf []float64, at int, rnd *rand.Rand) {
	sfxAdd(buf, at, 16, func(t, x float64) float64 {
		noise := 0.0
		if t < 0.0025 {
			noise = (rnd.Float64()*2 - 1) * 0.10 * (1 - t/0.0025)
		}
		v := (0.66*math.Sin(2*math.Pi*1900*t) + 0.34*math.Sin(2*math.Pi*650*t)) * sfxDecay(t, 255)
		return 0.14*v + noise*0.14
	})
}

func addWhoosh(buf []float64, at int, rnd *rand.Rand) {
	const dur = 420
	start := at * sfxRate / 1000
	n := dur * sfxRate / 1000
	y := 0.0
	for i := 0; i < n; i++ {
		p := start + i
		if p < 0 || p >= len(buf) {
			continue
		}
		x := float64(i) / float64(n-1)
		cut := 280 + 820*x/0.5
		if x > 0.5 {
			cut = 1100 - 780*(x-0.5)/0.5
		}
		a := 1 - math.Exp(-2*math.Pi*cut/sfxRate)
		y += a * ((rnd.Float64()*2 - 1) - y)
		env := math.Sin(math.Pi * x)
		buf[p] += 0.08 * y * env * env
	}
}

func addTone(buf []float64, at, durMS int, freq, peak, delay, decay float64) {
	start := at*sfxRate/1000 + int(delay*sfxRate)
	n := int(float64(durMS) / 1000 * sfxRate)
	for i := 0; i < n; i++ {
		p := start + i
		if p < 0 || p >= len(buf) {
			continue
		}
		t := float64(i) / sfxRate
		attack := min(1, t/0.008)
		wave := math.Sin(2*math.Pi*freq*t) + 0.28*math.Sin(2*math.Pi*freq*2*t)
		buf[p] += peak * wave * attack * math.Exp(-t*decay)
	}
}

func addChime(buf []float64, at int, status string) {
	f1, f2 := 587.33, 880.0
	if strings.HasPrefix(status, "2") {
		f1, f2 = 523.25, 783.99
	} else if strings.HasPrefix(status, "4") || strings.HasPrefix(status, "5") {
		f1, f2 = 440, 329.63
	}
	addTone(buf, at, 180, f1, 0.072, 0, 22)
	addTone(buf, at, 135, f2, 0.055, 0.045, 24)
}

func addPop(buf []float64, at int) {
	sfxAdd(buf, at, 85, func(t, x float64) float64 {
		phase := 2 * math.Pi * (740*t + 0.5*(1046.5-740)*t*x)
		attack := min(1, t/0.006)
		return 0.09 * math.Sin(phase) * attack * math.Exp(-t*38)
	})
}

func addKey(buf []float64, at int, idx int, rnd *rand.Rand) {
	freq := 900 + float64((idx*137)%400)
	sfxAdd(buf, at, 10, func(t, x float64) float64 {
		impulse := 0.0
		if t < 0.0015 {
			impulse = (rnd.Float64()*2 - 1) * 0.28
		}
		return 0.06 * (math.Sin(2*math.Pi*freq*t)*math.Exp(-t*360) + impulse)
	})
}

func addEnter(buf []float64, at int) {
	sfxAdd(buf, at, 16, func(t, x float64) float64 {
		v := 0.72*math.Sin(2*math.Pi*520*t) + 0.28*math.Sin(2*math.Pi*1200*t)
		return 0.09 * v * math.Exp(-t*230)
	})
}

func addTick(buf []float64, at int) {
	sfxAdd(buf, at, 12, func(t, x float64) float64 {
		return 0.08 * math.Sin(2*math.Pi*1350*t) * math.Exp(-t*300)
	})
}

func addVerdict(buf []float64, at int) {
	sfxAdd(buf, at, 460, func(t, x float64) float64 {
		smooth := func(v float64) float64 {
			v = max(0, min(1, v))
			return v * v * (3 - 2*v)
		}
		env := smooth(x/0.28) * smooth((1-x)/0.48)
		wave := math.Sin(2*math.Pi*196*t) + 0.58*math.Sin(2*math.Pi*293.66*t) + 0.38*math.Sin(2*math.Pi*392*t)
		return 0.10 * wave / 1.96 * env
	})
}

// renderSFX synthesizes events into a 48kHz 16-bit mono PCM WAV.
func renderSFX(events []sfxEvent, durationMS int, outPath string) error {
	if durationMS < 100 {
		durationMS = 100
	}
	buf := make([]float64, durationMS*sfxRate/1000)
	rnd := rand.New(rand.NewSource(42))
	for i, ev := range events {
		switch ev.kind {
		case "click":
			addClick(buf, ev.atMS, rnd)
		case "whoosh":
			addWhoosh(buf, ev.atMS, rnd)
		case "chime":
			addChime(buf, ev.atMS, ev.status)
		case "pop":
			addPop(buf, ev.atMS)
		case "key":
			addKey(buf, ev.atMS, i, rnd)
		case "enter":
			addEnter(buf, ev.atMS)
		case "tick":
			addTick(buf, ev.atMS)
		case "verdict":
			addVerdict(buf, ev.atMS)
		}
	}
	pcm := make([]byte, len(buf)*2)
	for i, v := range buf {
		v = math.Tanh(v)
		if v > 1 {
			v = 1
		} else if v < -1 {
			v = -1
		}
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(int16(math.Round(v*32767))))
	}
	dataSize := uint32(len(pcm))
	out := make([]byte, 44+len(pcm))
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], 36+dataSize)
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1)
	binary.LittleEndian.PutUint16(out[22:24], 1)
	binary.LittleEndian.PutUint32(out[24:28], sfxRate)
	binary.LittleEndian.PutUint32(out[28:32], sfxRate*2)
	binary.LittleEndian.PutUint16(out[32:34], 2)
	binary.LittleEndian.PutUint16(out[34:36], 16)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], dataSize)
	copy(out[44:], pcm)
	if err := os.WriteFile(outPath, out, 0o644); err != nil {
		return fmt.Errorf("write sfx wav: %w", err)
	}
	return nil
}
