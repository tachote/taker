package highlight

import (
	"regexp"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
)

type termPalette struct {
	muted, red, amber, green, cyan, blue, attr, str [3]uint8
}

func paletteFor(dark bool) termPalette {
	if dark {
		return termPalette{[3]uint8{0x8b, 0x94, 0x9e}, [3]uint8{0xf8, 0x51, 0x49}, [3]uint8{0xd2, 0x99, 0x22}, [3]uint8{0x3f, 0xb9, 0x50}, [3]uint8{0x39, 0xc5, 0xcf}, [3]uint8{0x58, 0xa6, 0xff}, [3]uint8{0x9e, 0xdc, 0xfe}, [3]uint8{0xce, 0x91, 0x78}}
	}
	return termPalette{[3]uint8{0x57, 0x60, 0x6a}, [3]uint8{0xcf, 0x22, 0x2e}, [3]uint8{0x9a, 0x67, 0x00}, [3]uint8{0x1a, 0x7f, 0x37}, [3]uint8{0x1b, 0x7c, 0x83}, [3]uint8{0x09, 0x69, 0xda}, [3]uint8{0x05, 0x62, 0x8a}, [3]uint8{0x0a, 0x30, 0x69}}
}

func termTok(text string, c [3]uint8) Token { return Token{Text: text, R: c[0], G: c[1], B: c[2]} }

func jsonTokens(text string, style *chroma.Style) ([]Token, bool) {
	if style == nil {
		style = styles.Fallback
	}
	lexer := lexers.Get("json")
	if lexer == nil {
		return nil, false
	}
	it, err := lexer.Tokenise(nil, text)
	if err != nil {
		return nil, false
	}
	fr, fg, fb := defaultText(style)
	var out []Token
	var b strings.Builder
	for t := it(); t != chroma.EOF; t = it() {
		if t.Value == "" {
			continue
		}
		r, g, bb := fr, fg, fb
		if c := style.Get(t.Type).Colour; c.IsSet() {
			r, g, bb = c.Red(), c.Green(), c.Blue()
		}
		out = append(out, Token{Text: t.Value, R: r, G: g, B: bb})
		b.WriteString(t.Value)
	}
	return out, b.String() == text
}

var (
	timestampRe = regexp.MustCompile(`^\[?(?:\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?Z?|\d{2}:\d{2}:\d{2}(?:\.\d+)?)\]?\s*`)
	severityRe  = regexp.MustCompile(`(^|\s)(ERROR|FATAL|CRITICAL|CRIT|PANIC|DENIED|FAILED|UNAUTHORIZED|FORBIDDEN|WARN|WARNING|INFO|SUCCESS|OK|PASSED|DEBUG|TRACE)(\s|$)`)
	keyValueRe  = regexp.MustCompile(`(^|\s)([a-zA-Z_][a-zA-Z0-9_.-]*)(=)([^\s]+)`)
)

type seg struct {
	a, b int
	c    [3]uint8
}

func quotedMask(s string) []bool {
	mask := make([]bool, len(s))
	var q byte
	esc := false
	for i := 0; i < len(s); i++ {
		if esc {
			mask[i], esc = true, false
			continue
		}
		if q != 0 {
			mask[i] = true
			if s[i] == '\\' {
				esc = true
			} else if s[i] == q {
				q = 0
			}
			continue
		}
		if s[i] == '\'' || s[i] == '"' {
			q = s[i]
			mask[i] = true
		}
	}
	return mask
}

func outsideQuotes(mask []bool, a, b int) bool {
	for i := a; i < b && i < len(mask); i++ {
		if mask[i] {
			return false
		}
	}
	return true
}

// ColorTermOutput applies restrained terminal-output semantics while keeping
// every rune exactly where it was. Lines already colored by ANSI or shell
// prompts are left untouched through skip.
func ColorTermOutput(lines []LineTokens, style *chroma.Style, dark bool, skip map[int]bool) {
	p := paletteFor(dark)
	base := [3]uint8{0xd4, 0xd4, 0xd4}
	if !dark {
		base = [3]uint8{0x24, 0x29, 0x2f}
	}
	for i := range lines {
		if lines[i].IsGap || skip[lines[i].LineNum] {
			continue
		}
		text := lines[i].Text()
		if text == "" {
			continue
		}
		orig := append([]Token(nil), lines[i].Tokens...)
		var out []Token
		trim := strings.TrimSpace(text)
		switch {
		case strings.HasPrefix(text, "* "):
			out = []Token{termTok(text, p.muted)}
		case strings.HasPrefix(text, "> ") || strings.HasPrefix(text, "< "):
			out = colorCurlLine(text, p, base)
		case (strings.HasPrefix(trim, "{") || strings.HasPrefix(trim, "[")) && (strings.Contains(trim, ":") || strings.HasSuffix(trim, "}") || strings.HasSuffix(trim, "]")):
			if toks, ok := jsonTokens(text, style); ok {
				out = toks
			}
		}
		if out == nil {
			out = colorLogLine(text, p, base)
		}
		var b strings.Builder
		for _, tk := range out {
			b.WriteString(tk.Text)
		}
		if b.String() == text {
			lines[i].Tokens = out
		} else {
			lines[i].Tokens = orig
		}
	}
}

func colorCurlLine(text string, p termPalette, base [3]uint8) []Token {
	pre := text[:2]
	rest := text[2:]
	out := []Token{termTok(pre, p.blue)}
	if text[0] == '<' {
		out[0] = termTok(pre, p.muted)
		fields := strings.Fields(rest)
		if len(fields) > 1 && strings.HasPrefix(fields[0], "HTTP/") {
			c := p.green
			if len(fields[1]) > 0 {
				switch fields[1][0] {
				case '3':
					c = p.amber
				case '4', '5':
					c = p.red
				}
			}
			out = append(out, termTok(fields[0], base), termTok(" ", base), termTok(fields[1], c))
			if len(rest) > len(fields[0])+1+len(fields[1]) {
				out = append(out, termTok(rest[len(fields[0])+1+len(fields[1]):], base))
			}
			return out
		}
	}
	if strings.HasPrefix(rest, "HTTP/") {
		out = append(out, termTok(rest, base))
		return out
	}
	if k := strings.Index(rest, ":"); k > 0 {
		out = append(out, termTok(rest[:k], p.attr), termTok(":", p.muted), termTok(rest[k+1:], base))
	} else {
		out = append(out, termTok(rest, base))
	}
	return out
}

func colorLogLine(text string, p termPalette, base [3]uint8) []Token {
	segs := []seg{}
	start := 0
	if loc := timestampRe.FindStringIndex(text); loc != nil {
		segs = append(segs, seg{loc[0], loc[1], p.muted})
		start = loc[1]
	}
	mask := quotedMask(text)
	for _, loc := range severityRe.FindAllStringIndex(text, -1) {
		word := text[loc[0]:loc[1]]
		lead := len(word) - len(strings.TrimLeft(word, " \t"))
		trail := len(word) - len(strings.TrimRight(word, " \t"))
		a, b := loc[0]+lead, loc[1]-trail
		if a < start || !outsideQuotes(mask, a, b) {
			continue
		}
		c := p.green
		switch text[a:b] {
		case "ERROR", "FATAL", "CRITICAL", "CRIT", "PANIC", "DENIED", "FAILED", "UNAUTHORIZED", "FORBIDDEN":
			c = p.red
		case "WARN", "WARNING":
			c = p.amber
		case "DEBUG", "TRACE":
			c = p.muted
		}
		segs = append(segs, seg{a, b, c})
	}
	for _, loc := range keyValueRe.FindAllStringIndex(text, -1) {
		a, b := loc[0], loc[1]
		if text[a] == ' ' || text[a] == '\t' {
			a++
		}
		if a < start || !outsideQuotes(mask, a, b) {
			continue
		}
		// One pass, no overlap: a severity token inside a value stays the value.
		overlap := false
		for _, q := range segs {
			overlap = overlap || a < q.b && b > q.a
		}
		if overlap {
			continue
		}
		keyEnd := a
		for keyEnd < b && (text[keyEnd] == '_' || text[keyEnd] == '.' || text[keyEnd] == '-' || text[keyEnd] >= '0' && text[keyEnd] <= '9' || text[keyEnd] >= 'A' && text[keyEnd] <= 'Z' || text[keyEnd] >= 'a' && text[keyEnd] <= 'z') {
			keyEnd++
		}
		segs = append(segs, seg{a, keyEnd, p.attr}, seg{keyEnd, keyEnd + 1, p.muted}, seg{keyEnd + 1, b, p.str})
	}
	if len(segs) == 0 {
		return nil
	}
	// Stable left-to-right layout; first match wins rare overlaps.
	for i := 1; i < len(segs); i++ {
		for j := i; j > 0 && segs[j].a < segs[j-1].a; j-- {
			segs[j], segs[j-1] = segs[j-1], segs[j]
		}
	}
	out := []Token{}
	pos := 0
	for _, q := range segs {
		if q.a < pos {
			continue
		}
		if q.a > pos {
			out = append(out, termTok(text[pos:q.a], base))
		}
		out = append(out, termTok(text[q.a:q.b], q.c))
		pos = q.b
	}
	if pos < len(text) {
		out = append(out, termTok(text[pos:], base))
	}
	return out
}
