package highlight

import (
	"regexp"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
)

// ShellLine colours one shell command line the way an interactive shell with
// syntax highlighting draws it. chroma's bash lexer only knows builtins,
// keywords, strings and variables: every external command (curl, grep, ls) and
// every flag comes back as plain Text, so a transcript's command line would
// read as one colour. ShellLine keeps the lexer's colours and adds three
// roles on top: the word in command position, flags (words that start with
// "-") and redirections.
//
// The tokens' text joins back to cmd exactly; ok is false when it would not
// (for example cmd holds a newline), so the caller can keep its plain colours.
func ShellLine(cmd string, style *chroma.Style) (toks []Token, ok bool) {
	if strings.ContainsAny(cmd, "\n\r") {
		return nil, false
	}
	if style == nil {
		style = styles.Fallback
	}
	lexer := lexers.Get("bash")
	if lexer == nil {
		return nil, false
	}
	it, err := lexer.Tokenise(nil, cmd)
	if err != nil {
		return nil, false
	}
	var all []chroma.Token
	for t := it(); t != chroma.EOF; t = it() {
		if t.Value != "" {
			all = append(all, t)
		}
	}

	fr, fg, fb := defaultText(style)
	colour := func(tt chroma.TokenType, alt ...chroma.TokenType) (uint8, uint8, uint8) {
		for _, t := range append([]chroma.TokenType{tt}, alt...) {
			if c := style.Get(t).Colour; c.IsSet() {
				return c.Red(), c.Green(), c.Blue()
			}
		}
		return fr, fg, fb
	}
	cr, cg, cb := colour(chroma.NameFunction, chroma.NameBuiltin)
	flr, flg, flb := colour(chroma.NameAttribute, chroma.NameTag, chroma.LiteralNumber)
	rr, rg, rb := colour(chroma.Operator, chroma.Punctuation)
	sr, sg, sb := colour(chroma.LiteralString, chroma.LiteralNumber)

	cmdPos := true       // the next word names a command
	assignValue := false // the next word is the value of VAR=, not a command
	var b strings.Builder
	for i, t := range all {
		b.WriteString(t.Value)
		r, g, bl := colour(t.Type)
		switch {
		case t.Type == chroma.Text && strings.TrimSpace(t.Value) == "":
			// Whitespace changes nothing.
		case t.Type == chroma.Text:
			switch {
			case assignValue:
				assignValue = false
			case cmdPos:
				r, g, bl = cr, cg, cb
				switch strings.TrimSpace(t.Value) {
				case "sudo", "env", "time", "nohup", "command", "exec":
					// Transparent wrappers pass command position through.
				default:
					cmdPos = false
				}
			case isRedirect(t.Value):
				r, g, bl = rr, rg, rb
			case strings.HasPrefix(t.Value, "-"):
				r, g, bl = flr, flg, flb
			}
		case t.Type == chroma.NameVariable && cmdPos && i+1 < len(all) &&
			all[i+1].Type == chroma.Operator && all[i+1].Value == "=":
			// VAR=value before a command: the command is still to come.
		case t.Type == chroma.Operator && t.Value == "=" && cmdPos:
			assignValue = true
		case t.Type == chroma.Punctuation || t.Type == chroma.Operator:
			if opensCommand(t.Value) {
				cmdPos = true
			}
		case t.Type.InCategory(chroma.Keyword):
			// if, then, do, while … are followed by a command; for, select,
			// case and in by a name or a word list.
			switch t.Value {
			case "for", "select", "case", "in":
				cmdPos = false
			default:
				cmdPos = true
			}
		default:
			if cmdPos && t.Type != chroma.TextWhitespace {
				cmdPos = false
			}
		}
		toks = appendShellDecorations(toks, t.Value, r, g, bl, flr, flg, flb, rr, rg, rb, sr, sg, sb)
	}
	if b.String() != cmd {
		return nil, false
	}
	return toks, true
}

// appendShellDecorations splits two roles the bash lexer leaves inside one
// plain word: --flag=value and URLs. Every split joins back byte for byte.
func appendShellDecorations(toks []Token, text string, r, g, b, fr, fg, fb, or, og, ob, sr, sg, sb uint8) []Token {
	if strings.HasPrefix(text, "http://") || strings.HasPrefix(text, "https://") {
		return append(toks, Token{Text: text, R: sr, G: sg, B: sb})
	}
	if strings.HasPrefix(text, "-") {
		if eq := strings.IndexByte(text, '='); eq > 0 {
			toks = append(toks,
				Token{Text: text[:eq], R: fr, G: fg, B: fb},
				Token{Text: "=", R: or, G: og, B: ob},
				Token{Text: text[eq+1:], R: sr, G: sg, B: sb})
			return toks
		}
	}
	return append(toks, Token{Text: text, R: r, G: g, B: b})
}

var shellPromptRe = regexp.MustCompile(`^([^\s@]+)@([^\s:]+)(:)([^\s]*)([\$#])( )`)

// SplitPrompt recognizes the shell prompts a transcript conventionally shows
// and returns the coloured prompt tokens plus the command after them.
func SplitPrompt(line string, style *chroma.Style, dark bool) ([]Token, string, bool) {
	green, red, blue, muted, plain := [3]uint8{0x3f, 0xb9, 0x50}, [3]uint8{0xf8, 0x51, 0x49}, [3]uint8{0x58, 0xa6, 0xff}, [3]uint8{0x8b, 0x94, 0x9e}, [3]uint8{0xd4, 0xd4, 0xd4}
	if !dark {
		green, red, blue, muted, plain = [3]uint8{0x1a, 0x7f, 0x37}, [3]uint8{0xcf, 0x22, 0x2e}, [3]uint8{0x09, 0x69, 0xda}, [3]uint8{0x57, 0x60, 0x6a}, [3]uint8{0x24, 0x29, 0x2f}
	}
	if strings.HasPrefix(line, "$ ") {
		return []Token{{Text: "$ ", R: green[0], G: green[1], B: green[2]}}, line[2:], true
	}
	m := shellPromptRe.FindStringSubmatch(line)
	if m == nil {
		return nil, "", false
	}
	uc := green
	if m[1] == "root" {
		uc = red
	}
	sc := green
	if m[5] == "#" {
		sc = red
	}
	toks := []Token{
		{Text: m[1] + "@" + m[2], R: uc[0], G: uc[1], B: uc[2]},
		{Text: ":", R: muted[0], G: muted[1], B: muted[2]},
		{Text: m[4], R: blue[0], G: blue[1], B: blue[2]},
		{Text: m[5] + " ", R: sc[0], G: sc[1], B: sc[2]},
	}
	if m[4] == "" {
		toks[2].R, toks[2].G, toks[2].B = plain[0], plain[1], plain[2]
	}
	promptLen := len(m[1]) + 1 + len(m[2]) + 1 + len(m[4]) + 2
	return toks, line[promptLen:], true
}

// opensCommand reports whether a shell operator is followed by a new command.
func opensCommand(op string) bool {
	switch strings.TrimSpace(op) {
	case "|", "||", "&&", ";", "&", "|&", "(", "{", "$(", "`", "!":
		return true
	}
	return false
}

// isRedirect reports whether a word is a redirection such as >, 2>&1 or
// 2>/dev/null, which the bash lexer leaves as plain Text.
func isRedirect(w string) bool {
	w = strings.TrimLeft(w, "0123456789&")
	return strings.HasPrefix(w, ">") || strings.HasPrefix(w, "<")
}
