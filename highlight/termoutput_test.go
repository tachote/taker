package highlight

import (
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2/styles"
)

func outputLines(lines ...string) []LineTokens {
	out := make([]LineTokens, len(lines))
	for i, s := range lines {
		out[i] = LineTokens{LineNum: i + 1, Tokens: []Token{{Text: s, R: 200, G: 200, B: 200}}}
	}
	return out
}

func assertTermRoundTrip(t *testing.T, lines []LineTokens, want []string) {
	t.Helper()
	for i, lt := range lines {
		if got := lt.Text(); got != want[i] {
			t.Fatalf("line %d changed: %q want %q", i+1, got, want[i])
		}
	}
}

func TestColorTermOutputSemanticsAndTextInvariant(t *testing.T) {
	src := []string{
		"2026-04-19T14:03:12Z ERROR uid=0(root) mode=strict",
		"* Connected to example.test",
		"> Host: example.test",
		"< HTTP/1.1 200 OK",
		`{"ok":true,"uid":0}`,
		`SELECT * FROM users WHERE x='x'OR'1'='1'`,
	}
	lines := outputLines(src...)
	ColorTermOutput(lines, styles.Fallback, true, nil)
	assertTermRoundTrip(t, lines, src)
	if len(lines[0].Tokens) < 3 {
		t.Fatalf("timestamp/severity/key-value line not segmented: %+v", lines[0].Tokens)
	}
	if len(lines[5].Tokens) != 1 {
		t.Fatalf("quoted SQL comparison was recolored: %+v", lines[5].Tokens)
	}
}

func TestColorTermOutputSkip(t *testing.T) {
	lines := outputLines("ERROR uid=0(root)")
	before := lines[0].Tokens
	ColorTermOutput(lines, styles.Fallback, true, map[int]bool{1: true})
	if len(lines[0].Tokens) != len(before) || lines[0].Tokens[0] != before[0] {
		t.Fatalf("skipped line changed: %+v", lines[0].Tokens)
	}
	if !strings.Contains(lines[0].Text(), "uid=0") {
		t.Fatal("text invariant broken")
	}
}
