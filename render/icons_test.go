package render

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	customfont "github.com/tachote/taker/font"
	"github.com/tachote/taker/highlight"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// Every codepoint in the icon tables must exist in the embedded font. A missing
// glyph renders as tofu in the tab bar, which is invisible until someone opens
// the PNG. sfnt.GlyphIndex is the check that works: font.Face.GlyphAdvance
// reports ok for a missing rune because it falls back to .notdef.
func TestIconGlyphsExist(t *testing.T) {
	f, err := sfnt.Parse(customfont.SymbolsTTF)
	if err != nil {
		t.Fatal(err)
	}
	var buf sfnt.Buffer

	check := func(what, key string, ic fileIcon) {
		g, err := f.GlyphIndex(&buf, ic.glyph)
		if err != nil {
			t.Errorf("%s[%q]: glyph %#x lookup failed: %v", what, key, ic.glyph, err)
			return
		}
		if g == 0 {
			t.Errorf("%s[%q]: glyph %#x is not in the embedded font", what, key, ic.glyph)
		}
		if ic.color.A == 0 {
			t.Errorf("%s[%q]: color is transparent", what, key)
		}
	}

	for ext, ic := range iconByExt {
		check("iconByExt", ext, ic)
	}
	for name, ic := range iconByName {
		check("iconByName", name, ic)
	}
	check("defaultIcon", "-", defaultIcon)

	// The icon face draws more than the tables: the tab's close × and the
	// glyph that sizes the icon cell. The embedded font is a subset, so every
	// Nerd Font codepoint written anywhere in the renderer has to be in it —
	// a subset that missed the × dropped it from every snap, and the table
	// checks above still passed.
	for _, r := range append([]rune{gClose, iconAdvanceProbe}, sourceIconRunes(t)...) {
		check("icon face", fmt.Sprintf("%U", r), fileIcon{glyph: r, color: rgb(1, 1, 1)})
	}
}

// sourceIconRunes collects every Private Use Area escape in the renderer's
// non-test sources: the codepoints font/subset.sh keeps. Escapes are the only
// way a Nerd Font codepoint is written here (see fileIcon), so a new icon
// cannot reach the image without passing through this list.
func sourceIconRunes(t *testing.T) []rune {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	esc := regexp.MustCompile(`\\u([0-9a-fA-F]{4})|\\U([0-9a-fA-F]{8})`)
	seen := map[rune]bool{}
	var out []rune
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range esc.FindAllStringSubmatch(string(src), -1) {
			v, _ := strconv.ParseUint(m[1]+m[2], 16, 32)
			r := rune(v)
			pua := (r >= 0xe000 && r <= 0xf8ff) || r >= 0xf0000
			if pua && !seen[r] {
				seen[r] = true
				out = append(out, r)
			}
		}
	}
	if len(out) < 50 {
		t.Fatalf("found only %d icon escapes; the source scan is broken", len(out))
	}
	return out
}

// The embedded Nerd Font is a subset of the release font. Pointed at the full
// font, this proves the subset draws every codepoint the renderer uses with
// the same mask, offset and advance, and keeps the face metrics the layout
// reads. font/subset.sh runs it after every subset; without the variable it
// is skipped, since the full font is not shipped.
func TestIconSubsetMatchesFullFont(t *testing.T) {
	path := os.Getenv("TAKER_FULL_NERD_FONT")
	if path == "" {
		t.Skip("set TAKER_FULL_NERD_FONT to the full SymbolsNerdFontMono-Regular.ttf")
	}
	full, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	face := func(ttf []byte) font.Face {
		f, err := opentype.Parse(ttf)
		if err != nil {
			t.Fatal(err)
		}
		fc, err := opentype.NewFace(f, &opentype.FaceOptions{Size: iconSizePt, DPI: fontDPI, Hinting: font.HintingFull})
		if err != nil {
			t.Fatal(err)
		}
		return fc
	}
	want, got := face(full), face(customfont.SymbolsTTF)
	if want.Metrics() != got.Metrics() {
		t.Errorf("face metrics differ: full %+v, subset %+v", want.Metrics(), got.Metrics())
	}
	runes := append([]rune{gClose, iconAdvanceProbe}, sourceIconRunes(t)...)
	for _, r := range runes {
		// Every sub-pixel phase the glyph cache can key on, in steps of 1/8px.
		for fx := fixed.Int26_6(0); fx < 64; fx += 8 {
			dot := fixed.Point26_6{X: fx, Y: fixed.I(40)}
			wdr, wm, wmp, wadv, wok := want.Glyph(dot, r)
			gdr, gm, gmp, gadv, gok := got.Glyph(dot, r)
			if wdr != gdr || wadv != gadv || wok != gok {
				t.Errorf("%U at phase %d: rect/advance %v %v %v, subset %v %v %v", r, fx, wdr, wadv, wok, gdr, gadv, gok)
				continue
			}
			for y := 0; y < wdr.Dy(); y++ {
				for x := 0; x < wdr.Dx(); x++ {
					_, _, _, wa := wm.At(wmp.X+x, wmp.Y+y).RGBA()
					_, _, _, ga := gm.At(gmp.X+x, gmp.Y+y).RGBA()
					if wa != ga {
						t.Fatalf("%U at phase %d: mask differs at (%d,%d)", r, fx, x, y)
					}
				}
			}
		}
	}
	t.Logf("%d codepoints identical in the subset (the explicit two repeat in the scan)", len(runes))
}

func TestIconFor(t *testing.T) {
	cases := []struct {
		title string
		want  rune
	}{
		// Extension lookup, case-insensitive, path-tolerant.
		{"main.go", iconByExt["go"].glyph},
		{"MAIN.GO", iconByExt["go"].glyph},
		{"src/auth/views.py", iconByExt["py"].glyph},
		{`src\auth\views.py`, iconByExt["py"].glyph},
		{"app.tsx", iconByExt["tsx"].glyph},

		// Whole-name lookup wins over the extension.
		{"go.mod", iconByName["go.mod"].glyph},
		{"package.json", iconByName["package.json"].glyph},
		{"deploy/Dockerfile", iconByName["dockerfile"].glyph},
		{"Makefile", iconByName["makefile"].glyph},

		// Prefix fallbacks.
		{"Dockerfile.prod", iconByName["dockerfile"].glyph},
		{".env.local", iconByName[".env"].glyph},
		{".env", iconByName[".env"].glyph},

		// A leading dot is a name, not an extension: ".gitignore" must not be
		// looked up as the extension "gitignore".
		{".gitignore", iconByName[".gitignore"].glyph},

		// Unknown falls back.
		{"weird.qqq", defaultIcon.glyph},
		{"noextension", defaultIcon.glyph},
		{"", defaultIcon.glyph},
	}
	for _, c := range cases {
		if got := iconFor(c.title).glyph; got != c.want {
			t.Errorf("iconFor(%q) = %#x, want %#x", c.title, got, c.want)
		}
	}
}

// The Burp panel header reuses UI fields that must be distinguishable, or the
// title strip, tab row and active-tab underline all render as one flat block.
func TestBurpThemeHeaderContrast(t *testing.T) {
	th, ok := Themes["burp"]
	if !ok {
		t.Fatal("burp theme missing; `taker http` defaults to it")
	}
	ui := th.UI
	pairs := []struct {
		name string
		a, b color.NRGBA
	}{
		{"title strip vs editor", ui.TabBarBg, ui.Bg},
		{"tab row vs editor", ui.ActiveTab, ui.Bg},
		{"active tab underline vs tab row", ui.TabAccent, ui.ActiveTab},
		{"active vs inactive tab text", ui.TabText, ui.LineNumFg},
		{"inactive vs disabled tab text", ui.LineNumFg, ui.GapFg},
	}
	for _, p := range pairs {
		if p.a == p.b {
			t.Errorf("%s: both %v", p.name, p.a)
		}
	}
}

// The two modes must not share geometry: an HTTP panel is denser than an editor
// and its header carries a tab row the editor tab bar does not.
func TestGeometryDiffersByMode(t *testing.T) {
	snap := geometryFor(false)
	burp := geometryFor(true)

	if burp.lineMul >= snap.lineMul {
		t.Errorf("http line height %v should be tighter than snap %v", burp.lineMul, snap.lineMul)
	}
	if burp.headerH <= snap.headerH {
		t.Errorf("http header %d should be taller than snap %d (title + tabs)", burp.headerH, snap.headerH)
	}
	if burp.headerH != burpTitleH+burpTabRowH {
		t.Errorf("http header %d != title %d + tabs %d", burp.headerH, burpTitleH, burpTabRowH)
	}
	// Burp reserves less room around the numbers than an editor does, even
	// though its line numbers start further in from the pane edge (18px, where
	// snap leaves 16): the right padding and the gap before the text are what
	// keep the panel dense.
	if burp.gutterL+burp.gutterR >= snap.gutterL+snap.gutterR {
		t.Errorf("Burp's gutter %d is not tighter than an editor's %d",
			burp.gutterL+burp.gutterR, snap.gutterL+snap.gutterR)
	}
}

func TestBurpTabs(t *testing.T) {
	req := burpTabs("Request", "GET / HTTP/1.1\nHost: x\n", paneWordsFor(""))
	res := burpTabs("Response", "HTTP/1.1 200 OK\n", paneWordsFor(""))
	if req[0].label != "Pretty" || res[0].label != "Pretty" {
		t.Error("Pretty must be first; the header underlines index 0 as active")
	}
	if req[0].disabled || res[0].disabled {
		t.Error("the active tab must not be dimmed")
	}
	if len(res) <= len(req) {
		t.Error("the response panel has an extra view (Render)")
	}
	if !res[len(res)-1].disabled {
		t.Error("Render is dimmed for a JSON body, like Burp")
	}

	// Burp adds an editor tab per detected payload type.
	withJWT := burpTabs("Request",
		"GET / HTTP/1.1\nAuthorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjMifQ.sig\n", paneWordsFor(""))
	if len(withJWT) != len(req)+1 || withJWT[len(withJWT)-1].label != "JSON Web Token" {
		t.Errorf("a request bearing a JWT should gain the JWT tab, got %+v", withJWT)
	}
	// Not every base64 blob is a JWT: both segments must decode to an object.
	if got := burpTabs("Request", "Authorization: Basic Zm9vOmJhcg==\n", paneWordsFor("")); len(got) != len(req) {
		t.Errorf("Basic auth must not add a JWT tab, got %+v", got)
	}

	// Burp only enables Render for markup.
	html := burpTabs("Response", "HTTP/1.1 200 OK\nContent-Type: text/html\n\n<html></html>", paneWordsFor(""))
	if html[len(html)-1].disabled {
		t.Error("Render should be enabled for an HTML body")
	}
}

func TestIsHTML(t *testing.T) {
	yes := []string{
		"HTTP/1.1 200 OK\nContent-Type: text/html; charset=utf-8\n",
		"HTTP/1.1 200 OK\nCONTENT-TYPE: TEXT/HTML\n",
		"HTTP/1.1 200 OK\n\n<!DOCTYPE html>\n",
		"HTTP/1.1 200 OK\n\n<html lang=\"en\">",
	}
	no := []string{
		"HTTP/1.1 200 OK\nContent-Type: application/json\n\n{}",
		"HTTP/1.1 204 No Content\n",
		"HTTP/1.1 200 OK\nContent-Type: text/plain\n\nnot <html-ish",
	}
	for _, m := range yes {
		if !isHTML(m) {
			t.Errorf("isHTML should be true for %q", m)
		}
	}
	for _, m := range no {
		if isHTML(m) {
			t.Errorf("isHTML should be false for %q", m)
		}
	}
}

// Guards against the class of bug this table replaced: two extensions of the
// same language drifting to different icons.
func TestIconFamiliesAgree(t *testing.T) {
	families := [][]string{
		{"c", "h"},
		{"cpp", "cc", "cxx", "hpp", "hh", "hxx"},
		{"js", "mjs", "cjs"},
		{"ts", "mts", "cts"},
		{"jsx", "tsx"},
		{"yaml", "yml"},
		{"html", "htm", "xhtml"},
		{"scss", "sass"},
		{"tf", "tfvars", "tfstate", "hcl"},
		{"sh", "bash", "zsh", "ksh", "fish"},
		{"ps1", "psm1", "psd1"},
		{"md", "markdown", "mdx"},
		{"clj", "cljs", "cljc", "edn"},
		{"erl", "hrl"},
		{"hs", "lhs"},
		{"pl", "pm"},
		{"ex", "exs"},
		{"kt", "kts"},
	}
	for _, fam := range families {
		first, ok := iconByExt[fam[0]]
		if !ok {
			t.Errorf("family head %q missing from iconByExt", fam[0])
			continue
		}
		for _, ext := range fam[1:] {
			ic, ok := iconByExt[ext]
			if !ok {
				t.Errorf("%q missing from iconByExt", ext)
				continue
			}
			if ic != first {
				t.Errorf("%q and %q disagree: %#x/%v vs %#x/%v",
					fam[0], ext, first.glyph, first.color, ic.glyph, ic.color)
			}
		}
	}
}

// TestContactSheet renders every table entry to labeled PNGs so a human can
// confirm each glyph is the logo it claims to be — the one thing
// TestIconGlyphsExist cannot check. Off by default:
//
//	ICON_SHEET=/tmp go test ./render/ -run ContactSheet -v
func TestContactSheet(t *testing.T) {
	dir := os.Getenv("ICON_SHEET")
	if dir == "" {
		t.Skip("set ICON_SHEET=<dir> to render the sheets")
	}

	m, err := loadMetrics()
	if err != nil {
		t.Fatal(err)
	}
	iconFace, err := customfont.LoadIconFace(22, fontDPI)
	if err != nil {
		t.Fatal(err)
	}

	type entry struct {
		key string
		ic  fileIcon
	}
	var all []entry
	for k, v := range iconByExt {
		all = append(all, entry{"." + k, v})
	}
	for k, v := range iconByName {
		all = append(all, entry{k, v})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].key < all[j].key })

	const cols, cellW, cellH, perSheet = 8, 190, 120, 80
	for s := 0; s*perSheet < len(all); s++ {
		chunk := all[s*perSheet:]
		if len(chunk) > perSheet {
			chunk = chunk[:perSheet]
		}
		rows := (len(chunk) + cols - 1) / cols
		img := image.NewNRGBA(image.Rect(0, 0, cols*cellW, rows*cellH))
		fillRect(img, img.Bounds(), rgb(0x1e, 0x1e, 0x1e))
		for i, e := range chunk {
			cx, cy := (i%cols)*cellW, (i/cols)*cellH
			fillRect(img, image.Rect(cx, cy, cx+cellW, cy+1), rgb(0x3c, 0x3c, 0x3c))
			fillRect(img, image.Rect(cx, cy, cx+1, cy+cellH), rgb(0x3c, 0x3c, 0x3c))
			adv, _ := iconFace.GlyphAdvance(e.ic.glyph)
			drawString(img, iconFace, string(e.ic.glyph), cx+(cellW-int(adv>>6))/2, cy+62, e.ic.color)
			drawString(img, m.face, e.key, cx+8, cy+92, rgb(0xd4, 0xd4, 0xd4))
			drawString(img, m.face, fmt.Sprintf("%04x", e.ic.glyph), cx+8, cy+112, rgb(0x6a, 0x99, 0x55))
		}
		path := fmt.Sprintf("%s/icons-%d.png", dir, s)
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
		t.Logf("wrote %s", path)
	}
	t.Logf("%d entries across %d sheets", len(all), (len(all)+perSheet-1)/perSheet)
}

// An icon drawn too dark disappears against the tab bar. That failure is
// invisible in review — the codepoint is right, the color compiles — and was
// found three separate times by eye. This checks the whole table at once.
func TestIconColorsAreVisible(t *testing.T) {
	// Rec. 709 luminance. Tab backgrounds sit near 0x22–0x25; the darkest
	// entry verified as legible by eye is #005f87 at ~78.
	const floor = 55
	lum := func(c color.NRGBA) float64 {
		return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
	}
	check := func(what, key string, ic fileIcon) {
		if l := lum(ic.color); l < floor {
			t.Errorf("%s[%q] luminance %.0f < %d; invisible on the tab bar (%v)",
				what, key, l, floor, ic.color)
		}
	}
	for ext, ic := range iconByExt {
		check("iconByExt", ext, ic)
	}
	for name, ic := range iconByName {
		check("iconByName", name, ic)
	}
	check("defaultIcon", "-", defaultIcon)
}

// Keys that iconFor can never produce would be dead entries.
func TestIconKeysAreReachable(t *testing.T) {
	for ext := range iconByExt {
		if ext != strings.ToLower(ext) {
			t.Errorf("iconByExt[%q] is not lowercase; lookups are lowercased", ext)
		}
		if strings.HasPrefix(ext, ".") {
			t.Errorf("iconByExt[%q] has a leading dot; the dot is stripped before lookup", ext)
		}
	}
	for name := range iconByName {
		if name != strings.ToLower(name) {
			t.Errorf("iconByName[%q] is not lowercase", name)
		}
	}
}

// A palette built for one lexer must not be offered for code: it defines only
// that lexer's token types, so every other language falls back to the plain
// text color and renders with no highlighting at all.
func TestHTTPOnlyThemeCoversOnlyHTTP(t *testing.T) {
	if !BurpTheme.HTTPOnly {
		t.Error("burp must be marked HTTPOnly; offering it for code renders flat")
	}
	for name, th := range Themes {
		if name != "burp" && th.HTTPOnly {
			t.Errorf("theme %q is marked HTTPOnly; is that intended?", name)
		}
	}

	// This used to assert that BurpStyle renders Java flat, as a proxy for "this
	// palette is not for code". Burp's real message-editor palette does colour a
	// structured body — that is what it is for, and json bodies were the reason
	// the invented palette was replaced — so the proxy is gone. What keeps the
	// theme out of code evidence is `HTTPOnly`, which the CLI enforces by
	// refusing `-T burp` outside `taker http`.
	if DefaultTheme == BurpTheme {
		t.Error("the Burp palette must not be the default for code")
	}

	// The style must still colour a *message body*, or the fidelity this
	// palette exists for is gone.
	body := `{"role":"admin","n":42,"ok":true}`
	lines, err := highlight.Tokenize("POST /x HTTP/1.1\nContent-Type: application/json\n\n"+body,
		"http", "x.http", BurpStyle)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[color.NRGBA]bool{}
	for _, l := range lines {
		for _, tok := range l.Tokens {
			seen[color.NRGBA{tok.R, tok.G, tok.B, 0xff}] = true
		}
	}
	for _, want := range []color.NRGBA{burpString, burpNumber, burpLiteral, burpNameTag} {
		if !seen[want] {
			t.Errorf("json body is missing %v; the message palette lost a class", want)
		}
	}
}

// The HTTP palette is not eyeballed: every value comes from Burp Suite's own
// theme definition (burp/theme/DarkTheme.json in the application bundle,
// colors.ui.editor.message). Gulps of anti-aliased screenshot pixels are how an
// invented rule about "hex-looking" cookie values got into this renderer once
// already, so the numbers are pinned here with their source.
func TestBurpPaletteMatchesBurpTheme(t *testing.T) {
	want := []struct {
		role string
		got  color.NRGBA
		hex  uint32
	}{
		{"httpFirstLine/headerName", burpLineColour, 0xd1e8f9},
		{"headerValue", burpHeaderValue, 0xbababa},
		{"cookieName/paramName", burpParamName, 0xbbcdfF},
		{"cookieValue/paramValue", burpParamValue, 0xa5c35b},
		{"text", burpBodyText, 0xcecece},
		{"literalString", burpString, 0x93c763},
		{"literalNumber", burpNumber, 0x79c1f4},
		{"literalBoolean", burpLiteral, 0xff9e57},
		{"tagName/variable", burpNameTag, 0xe9c063},
		{"comment", burpComment, 0xa3baba},
		{"lineNumbers", BurpTheme.UI.LineNumFg, 0xa0a0a0},
		{"gutterBorder", BurpTheme.UI.GutterSep, 0x555555},
	}
	for _, w := range want {
		if w.got != rgb(uint8(w.hex>>16), uint8(w.hex>>8&0xff), uint8(w.hex&0xff)) {
			t.Errorf("%s = %v, want #%06x from Burp's theme", w.role, w.got, w.hex)
		}
	}
}
