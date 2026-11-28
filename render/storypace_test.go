package render

import (
	"math"
	"testing"
)

// PaceStory's numbers are the render's: each beat starts where the GIF's
// phase for it starts, takes what beatMS asks for to type and read, and
// stays inside its step.
func TestPaceStoryMatchesRender(t *testing.T) {
	steps := storySteps(t)
	cfg := &StoryConfig{Steps: steps, Theme: DefaultTheme, Speed: 1.5, HoldMS: 1000, LastHoldMS: 2000}
	g, err := RenderStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pace, err := PaceStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(pace) != len(g.Steps) {
		t.Fatalf("%d steps paced, %d rendered", len(pace), len(g.Steps))
	}
	for i, sp := range pace {
		tm := g.Steps[i]
		if sp.DurMS != tm.EndMS-tm.StartMS {
			t.Errorf("step %d: paced %d ms, rendered %d", i, sp.DurMS, tm.EndMS-tm.StartMS)
		}
		if len(sp.Beats) != len(steps[i].Beats) {
			t.Fatalf("step %d: %d beats paced, %d given", i, len(sp.Beats), len(steps[i].Beats))
		}
		for _, b := range sp.Beats {
			for _, ph := range tm.Phases {
				if ph.Beat == b.Beat && ph.StartMS != tm.StartMS+b.StartMS {
					t.Errorf("step %d beat %d starts at %d, its phase at %d", i, b.Beat, tm.StartMS+b.StartMS, ph.StartMS)
				}
			}
			need := beatMS(steps[i].Beats[b.Beat], 1.5)
			if got := float64(b.TypedMS + b.ReadMS); math.Abs(got-need) > 2 {
				t.Errorf("step %d beat %d: typed+read %v, beatMS %v", i, b.Beat, got, need)
			}
			if b.TypedMS <= 0 || b.EndMS <= b.StartMS || b.EndMS > sp.DurMS {
				t.Errorf("step %d beat %d: %+v (step %d ms)", i, b.Beat, b, sp.DurMS)
			}
			if b.EndMS-b.StartMS+1 < int(need) {
				t.Errorf("step %d beat %d: shown %d ms, needs %.0f", i, b.Beat, b.EndMS-b.StartMS, need)
			}
		}
	}
}
