package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// auditRun runs a flow spec with --json and keyframes and returns the exit
// code, the report text, stderr and every text the outputs carry (the GIF
// comment and the report), so a test can look for a secret anywhere.
func auditRun(t *testing.T, dir string, spec any, extra ...string) (int, Report, string, string) {
	t.Helper()
	writeSpec(t, dir, "spec.json", spec)
	args := append([]string{"flow", "--spec", "spec.json", "-o", "o.gif", "--keyframes", "kf", "--json"}, extra...)
	code, stdout, stderr := runTaker(t, dir, args...)
	all := stdout + "\n" + stderr
	var rep Report
	if code == 0 {
		rep = decodeReport(t, stdout)
		data, err := os.ReadFile(filepath.Join(dir, "o.gif"))
		if err != nil {
			t.Fatal(err)
		}
		all += "\n" + strings.Join(gifComments(t, data), "\n")
	}
	return code, rep, stderr, all
}

func noSecret(t *testing.T, all string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(all, s) {
			t.Errorf("output carries %q:\n%s", s, all)
		}
	}
}

// Audit t4: each entry of a spec's redact_re is one pattern. The comma
// rejoin glued the two below into one regex that matched nothing.
func TestFlowSpecRedactReKeepsPatternsApart(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"req.http": "GET /me HTTP/1.1\nHost: api.example.test\n\n",
		"res.http": "HTTP/1.1 200 OK\nContent-Type: application/json\n\n{\"user\":\"ana\",\"secret\":\"PWSECRET42\"}\nAuthorization: Bearer TOKSECRETXYZ\n",
	})
	code, rep, stderr, all := auditRun(t, dir, obj{
		"title":     "Fused",
		"redact_re": []any{`"secret":"[^"]+"}`, `Bearer [A-Za-z0-9]+`},
		"steps": []any{obj{"kind": "http", "request": "req.http", "response": "res.http",
			"say": "The body carries Bearer TOKSECRETXYZ."}},
	})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if rep.Redactions < 2 || rep.Steps[0].Redactions == nil || *rep.Steps[0].Redactions < 2 {
		t.Errorf("redactions = %d, want both patterns to box", rep.Redactions)
	}
	if len(rep.Warnings) != 0 {
		t.Errorf("warnings = %q", rep.Warnings)
	}
	noSecret(t, all, "PWSECRET42", "TOKSECRETXYZ")
}
