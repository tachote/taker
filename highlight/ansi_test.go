package highlight

import (
	"strings"
	"testing"
)

func ansiLine(text string) []LineTokens {
	return []LineTokens{{LineNum: 1, Tokens: []Token{{Text: text, R: 200, G: 200, B: 200}}}}
}

func joined(toks []Token) string {
	var b strings.Builder
	for _, t := range toks {
		b.WriteString(t.Text)
	}
	return b.String()
}

func TestApplyANSIColorsSGRAndPreservesText(t *testing.T) {
	lines := ansiLine("red plain")
	colored := ApplyANSIColors(lines, "\x1b[31mred\x1b[0m plain\n", 30, 30, 30)
	if !colored[1] {
		t.Fatal("line was not marked ANSI-colored")
	}
	if got := joined(lines[0].Tokens); got != "red plain" {
		t.Fatalf("text changed to %q", got)
	}
	if len(lines[0].Tokens) < 2 || lines[0].Tokens[0].Text != "red" || lines[0].Tokens[0].G > 220 {
		t.Fatalf("red run not isolated/colored: %+v", lines[0].Tokens)
	}
}

func TestApplyANSIColorsBoldDim256AndTruecolor(t *testing.T) {
	for name, tc := range map[string]struct {
		raw, text string
		needle    string
	}{
		"bold":      {"\x1b[1;31mred\x1b[0m\n", "red", "red"},
		"dim":       {"\x1b[32;2mdim\x1b[0m\n", "dim", "dim"},
		"256":       {"\x1b[38;5;196mred\x1b[0m\n", "red", "red"},
		"truecolor": {"\x1b[38;2;10;20;30mred\x1b[0m\n", "red", "red"},
	} {
		t.Run(name, func(t *testing.T) {
			lines := ansiLine(tc.text)
			if !ApplyANSIColors(lines, tc.raw, 30, 30, 30)[1] {
				t.Fatal("not colored")
			}
			if joined(lines[0].Tokens) != tc.text {
				t.Fatalf("text changed: %q", joined(lines[0].Tokens))
			}
			found := false
			for _, tk := range lines[0].Tokens {
				if tk.Text == tc.needle {
					found = true
				}
			}
			if !found {
				t.Fatalf("colored run missing: %+v", lines[0].Tokens)
			}
		})
	}
}

func TestApplyANSIColorsLiftsLowContrastAndSkipsMismatch(t *testing.T) {
	lines := ansiLine("blue")
	ApplyANSIColors(lines, "\x1b[34mblue\x1b[0m\n", 30, 30, 30)
	c := lines[0].Tokens[0]
	if ansiContrast(c.R, c.G, c.B, 30, 30, 30) < 4.2 {
		t.Fatalf("dark blue was not lifted: #%02x%02x%02x", c.R, c.G, c.B)
	}

	bad := []LineTokens{{LineNum: 1, Tokens: []Token{{Text: "abc", R: 1, G: 2, B: 3}}}}
	before := joined(bad[0].Tokens)
	if ApplyANSIColors(bad, "\x1b[31mabcd\x1b[0m\n", 30, 30, 30)[1] {
		t.Fatal("mismatched raw line was colored")
	}
	if joined(bad[0].Tokens) != before || bad[0].Tokens[0].R != 1 {
		t.Fatalf("mismatched line changed: %+v", bad[0].Tokens)
	}
}
