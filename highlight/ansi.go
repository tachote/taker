package highlight

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var ansiPattern = regexp.MustCompile("\x1b\\[[0-9;:?!]*[ -/]*[@-~]|\x1b\\][^\a\x1b]*(?:\a|\x1b\\\\)|\x1b[()][0-9A-B]|\x1b[=>NO]|\x0f|\x0e")

type ansiState struct {
	set, bold, dim bool
	std            int // base standard color index, -1 when RGB/256-color
	r, g, b        uint8
}

type ansiCell struct {
	set bool
	rgb [3]uint8
}

func ansiLum(r, g, b uint8) float64 {
	f := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*f(r) + 0.7152*f(g) + 0.0722*f(b)
}

func ansiContrast(r1, g1, b1, r2, g2, b2 uint8) float64 {
	a, b := ansiLum(r1, g1, b1), ansiLum(r2, g2, b2)
	if a < b {
		a, b = b, a
	}
	return (a + 0.05) / (b + 0.05)
}

func ansiStd(n int, bright, dark bool) [3]uint8 {
	// Modern editor-terminal palettes, with light-theme entries dark enough to read.
	darkPal := [][3]uint8{{0x18, 0x18, 0x18}, {0xf8, 0x51, 0x49}, {0x3f, 0xb9, 0x50}, {0xd2, 0x99, 0x22}, {0x58, 0xa6, 0xff}, {0xbc, 0x8c, 0xff}, {0x39, 0xc5, 0xcf}, {0xb1, 0xba, 0xc4}}
	lightPal := [][3]uint8{{0x24, 0x29, 0x2f}, {0xcf, 0x22, 0x2e}, {0x1a, 0x7f, 0x37}, {0x9a, 0x67, 0x00}, {0x09, 0x69, 0xda}, {0x82, 0x50, 0xdf}, {0x1b, 0x7c, 0x83}, {0x57, 0x60, 0x6a}}
	c := darkPal[n]
	if !dark {
		c = lightPal[n]
	}
	if bright && dark {
		mix := func(v int) uint8 { return uint8(min(255, v+35)) }
		c = [3]uint8{mix(int(c[0])), mix(int(c[1])), mix(int(c[2]))}
	}
	return c
}

func ansi256(n int) [3]uint8 {
	basic := [16][3]uint8{{0, 0, 0}, {0x80, 0, 0}, {0, 0x80, 0}, {0x80, 0x80, 0}, {0, 0, 0x80}, {0x80, 0, 0x80}, {0, 0x80, 0x80}, {0xc0, 0xc0, 0xc0}, {0x80, 0x80, 0x80}, {0xff, 0, 0}, {0, 0xff, 0}, {0xff, 0xff, 0}, {0, 0, 0xff}, {0xff, 0, 0xff}, {0, 0xff, 0xff}, {0xff, 0xff, 0xff}}
	if n < 16 {
		return basic[n]
	}
	if n >= 232 {
		v := uint8(8 + (n-232)*10)
		return [3]uint8{v, v, v}
	}
	n -= 16
	lv := func(x int) uint8 {
		if x == 0 {
			return 0
		}
		return uint8(55 + 40*x)
	}
	return [3]uint8{lv(n / 36), lv((n / 6) % 6), lv(n % 6)}
}

func parseSGR(st *ansiState, params string, dark bool) {
	fields := strings.Split(params, ";")
	if params == "" {
		fields = []string{"0"}
	}
	num := func(i int) int {
		if i >= len(fields) || fields[i] == "" {
			return 0
		}
		n, _ := strconv.Atoi(fields[i])
		return n
	}
	for i := 0; i < len(fields); i++ {
		switch n := num(i); {
		case n == 0:
			*st = ansiState{std: -1}
		case n == 1:
			st.bold, st.dim = true, false
			if st.set && st.std >= 0 {
				c := ansiStd(st.std, true, dark)
				st.r, st.g, st.b = c[0], c[1], c[2]
			}
		case n == 2:
			st.dim, st.bold = true, false
		case n == 22:
			st.bold, st.dim = false, false
		case n >= 30 && n <= 37:
			c := ansiStd(n-30, st.bold, dark)
			st.set, st.std, st.r, st.g, st.b = true, n-30, c[0], c[1], c[2]
		case n >= 90 && n <= 97:
			c := ansiStd(n-90, true, dark)
			st.set, st.std, st.r, st.g, st.b = true, n-90, c[0], c[1], c[2]
		case n == 39:
			st.set = false
		case n == 38 && num(i+1) == 5:
			c := ansi256(num(i + 2))
			st.set, st.std, st.r, st.g, st.b = true, -1, c[0], c[1], c[2]
			i += 2
		case n == 38 && num(i+1) == 2:
			st.set, st.std, st.r, st.g, st.b = true, -1, uint8(num(i+2)), uint8(num(i+3)), uint8(num(i+4))
			i += 4
		}
	}
}

func liftANSIColor(c [3]uint8, st ansiState, br, bg, bb uint8) [3]uint8 {
	if st.dim {
		m := func(v, base uint8) uint8 { return uint8(float64(base) + 0.6*(float64(v)-float64(base))) }
		c = [3]uint8{m(c[0], br), m(c[1], bg), m(c[2], bb)}
	}
	if ansiContrast(c[0], c[1], c[2], br, bg, bb) >= 4.2 {
		return c
	}
	dark := ansiLum(br, bg, bb) < 0.25
	target := [3]uint8{0, 0, 0}
	if dark {
		target = [3]uint8{255, 255, 255}
	}
	// Move most of the way toward the readable pole without erasing the hue.
	m := func(v, t uint8) uint8 { return uint8(float64(v)*0.25 + float64(t)*0.75) }
	out := [3]uint8{m(c[0], target[0]), m(c[1], target[1]), m(c[2], target[2])}
	for k := 0; k < 4 && ansiContrast(out[0], out[1], out[2], br, bg, bb) < 4.2; k++ {
		mixv := func(v, t uint8) uint8 { return uint8(float64(v)*0.45 + float64(t)*0.55) }
		out = [3]uint8{mixv(out[0], target[0]), mixv(out[1], target[1]), mixv(out[2], target[2])}
	}
	return out
}

// ApplyANSIColors repaints terminal lines from the raw transcript's SGR
// state. Escapes still never enter the text: only colours are transferred,
// and a line whose visible rune count differs is left untouched.
func ApplyANSIColors(lines []LineTokens, raw string, bgR, bgG, bgB uint8) map[int]bool {
	dark := ansiLum(bgR, bgG, bgB) < 0.25
	st := ansiState{std: -1}
	var rows [][]ansiCell
	row := []ansiCell{}
	col := 0
	flush := func() { rows = append(rows, row); row = nil; col = 0 }
	for i := 0; i < len(raw); {
		if raw[i] == '\x1b' || raw[i] == '\x0f' || raw[i] == '\x0e' {
			m := ansiPattern.FindString(raw[i:])
			if m != "" && strings.HasPrefix(raw[i:], m) {
				if strings.HasPrefix(m, "\x1b[") && strings.HasSuffix(m, "m") {
					parseSGR(&st, m[2:len(m)-1], dark)
				}
				i += len(m)
				continue
			}
		}
		r, sz := utf8.DecodeRuneInString(raw[i:])
		i += sz
		switch r {
		case '\r':
			if i < len(raw) && raw[i] == '\n' {
				i++
			}
			flush()
		case '\n':
			flush()
		case '\t':
			n := 8 - col%8
			for j := 0; j < n; j++ {
				row = append(row, ansiCell{})
			}
			col += n
		default:
			cell := ansiCell{}
			if st.set || st.dim {
				c := [3]uint8{st.r, st.g, st.b}
				if !st.set {
					c = [3]uint8{205, 205, 205}
				}
				cell = ansiCell{true, liftANSIColor(c, st, bgR, bgG, bgB)}
			}
			row = append(row, cell)
			col++
		}
	}
	if len(row) > 0 || len(rows) == 0 {
		rows = append(rows, row)
	}
	colored := map[int]bool{}
	for i := range lines {
		if lines[i].IsGap || lines[i].LineNum-1 < 0 || lines[i].LineNum-1 >= len(rows) {
			continue
		}
		cells := rows[lines[i].LineNum-1]
		any := false
		for _, c := range cells {
			any = any || c.set
		}
		text := lines[i].Text()
		if !any || len(cells) != utf8.RuneCountInString(text) {
			continue
		}
		base := Token{R: 212, G: 212, B: 212}
		if len(lines[i].Tokens) > 0 {
			base = lines[i].Tokens[0]
		}
		var out []Token
		pos := 0
		for pos < len(cells) {
			end := pos + 1
			for end < len(cells) && cells[end] == cells[pos] {
				end++
			}
			runes := []rune(text)
			tk := Token{Text: string(runes[pos:end]), R: base.R, G: base.G, B: base.B}
			if cells[pos].set {
				tk.R, tk.G, tk.B = cells[pos].rgb[0], cells[pos].rgb[1], cells[pos].rgb[2]
			}
			out = append(out, tk)
			pos = end
		}
		var b strings.Builder
		for _, tk := range out {
			b.WriteString(tk.Text)
		}
		if b.String() == text {
			lines[i].Tokens = out
			colored[lines[i].LineNum] = true
		}
	}
	return colored
}
