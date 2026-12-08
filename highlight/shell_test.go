package highlight

import (
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2/styles"
)

func TestShellLineKeepsTextAndColoursRoles(t *testing.T) {
	style := styles.Get("monokai")
	cases := []string{
		`curl -s -H "A: $T" https://x/y | jq .r && FOO=bar ls -la --color=never 2>/dev/null; (cd /tmp || exit 1) > o.txt`,
		`for f in *.txt; do wc -l "$f"; done`,
		`echo 'it'\''s' # comment`,
		``,
	}
	for _, c := range cases {
		toks, ok := ShellLine(c, style)
		if !ok {
			t.Fatalf("ShellLine(%q) not ok", c)
		}
		var b strings.Builder
		for _, tk := range toks {
			b.WriteString(tk.Text)
		}
		if b.String() != c {
			t.Errorf("text changed: got %q want %q", b.String(), c)
		}
	}

	toks, _ := ShellLine(`FOO=bar grep -rn x | wc -l`, style)
	colour := map[string][3]uint8{}
	for _, tk := range toks {
		colour[tk.Text] = [3]uint8{tk.R, tk.G, tk.B}
	}
	if colour["grep"] != colour["wc"] {
		t.Errorf("commands in two positions got different colours: grep %v wc %v", colour["grep"], colour["wc"])
	}
	if colour["grep"] == colour["x"] {
		t.Errorf("command and argument share a colour %v", colour["x"])
	}
	if colour["-rn"] != colour["-l"] || colour["-rn"] == colour["x"] {
		t.Errorf("flags not coloured as flags: -rn %v -l %v arg %v", colour["-rn"], colour["-l"], colour["x"])
	}
	if colour["bar"] == colour["grep"] {
		t.Errorf("the value of FOO= was coloured as a command")
	}

	toks, _ = ShellLine(`for f in a; do ls; done`, style)
	for _, tk := range toks {
		if tk.Text == "f" && [3]uint8{tk.R, tk.G, tk.B} == colour["grep"] {
			t.Errorf("the loop variable was coloured as a command")
		}
	}
	if _, ok := ShellLine("a\nb", style); ok {
		t.Errorf("a two-line input must not be ok")
	}
}

func TestSplitPromptForms(t *testing.T) {
	for _, line := range []string{"$ id", "dev@prod-api:~/app$ grep x", "root@web01:/var/log# id"} {
		prompt, cmd, ok := SplitPrompt(line, styles.Fallback, true)
		if !ok || cmd == "" || len(prompt) == 0 {
			t.Errorf("SplitPrompt(%q) = %v %q %v", line, prompt, cmd, ok)
			continue
		}
		var b strings.Builder
		for _, tk := range prompt {
			b.WriteString(tk.Text)
		}
		if b.String()+cmd != line {
			t.Errorf("SplitPrompt(%q) does not round-trip", line)
		}
	}
	if _, _, ok := SplitPrompt("# comment", styles.Fallback, true); ok {
		t.Error("bare comment matched as a root prompt")
	}
}

func TestShellLineFlagEqualsURLAndSudo(t *testing.T) {
	style := styles.Fallback
	for _, cmd := range []string{`curl --format=json https://example.test/x`, `sudo grep -n x /var/log/auth.log`} {
		toks, ok := ShellLine(cmd, style)
		if !ok {
			t.Fatalf("ShellLine(%q) not ok", cmd)
		}
		if joinedShell(toks) != cmd {
			t.Fatalf("text changed: %q", joinedShell(toks))
		}
	}
	toks, _ := ShellLine(`curl --format=json https://example.test/x`, style)
	parts := map[string]bool{}
	for _, tk := range toks {
		parts[tk.Text] = true
	}
	if !parts["--format"] || !parts["="] || !parts["json"] {
		t.Errorf("--format=json was not split: %+v", toks)
	}
	toks, _ = ShellLine(`sudo grep x`, style)
	colors := map[string][3]uint8{}
	for _, tk := range toks {
		colors[tk.Text] = [3]uint8{tk.R, tk.G, tk.B}
	}
	if colors["sudo"] != colors["grep"] {
		t.Errorf("sudo and grep not both command-colored: %+v", colors)
	}
}

func joinedShell(toks []Token) string {
	var b strings.Builder
	for _, tk := range toks {
		b.WriteString(tk.Text)
	}
	return b.String()
}
