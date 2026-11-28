package main

// topErgo reads the top-level keys that only steer the checks around a
// render, not the render itself: "target_s", the seconds one pass of the
// video should stay under.
func (sp *flowSpec) topErgo(g *getter, top map[string]any) []error {
	v, ok := top["target_s"]
	if !ok {
		return nil
	}
	sp.TargetS = g.float("target_s", v)
	if g.bad["target_s"] {
		return nil
	}
	if !(sp.TargetS >= 1 && sp.TargetS <= 600) {
		return []error{usageAt("target_s", "must be 1 to 600 seconds, got %g", sp.TargetS)}
	}
	return nil
}
