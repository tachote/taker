package main

import (
	"strings"
	"testing"
)

// Narration that does not fit is refused beat by beat, each with how much
// fits and where to split it, and the split never cuts a secret in two.
func TestFlowNarrationBudget(t *testing.T) {
	dir := specDir(t)
	long := strings.Repeat("The server never checks who owns the invoice. ", 12)
	s := goodSpec()
	steps := s["steps"].([]any)
	steps[1].(obj)["say"] = long
	steps[2].(obj)["say"] = []any{"Short.", "With " + specSecret + " anyone reads them, " + long}
	writeSpec(t, dir, "s.json", s)
	code, stdout, stderr := runTaker(t, dir, "flow", "--spec", "s.json", "-o", "o.gif", "--dry-run", "--json")
	if code != exitUsage {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	if strings.Contains(stdout+stderr, specSecret) {
		t.Error("the budget echoes the secret")
	}
	rep := decodeReport(t, stdout)
	if rep.Error == nil || len(rep.Error.Issues) != 2 {
		t.Fatalf("error = %+v", rep.Error)
	}
	for i, path := range []string{"steps[1].say", "steps[2].say[1]"} {
		is := rep.Error.Issues[i]
		if is.Path != path || !strings.Contains(is.Message, "characters fit in 2 lines at this width, got") {
			t.Errorf("issue %d = %+v", i, is)
		}
		if !strings.Contains(is.Help, "split after '") || !strings.Contains(is.Help, "invoice.'") {
			t.Errorf("issue %d help = %q, want a split at a sentence end", i, is.Help)
		}
	}
}
