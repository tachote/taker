package render

import (
	"image"
	"image/color"
	"strings"

	"golang.org/x/image/draw"
)

// A browser frame sets a screenshot in a window with an address bar: the
// picture of a page says where it was taken. The screenshot's pixels are
// copied as they are; the bar is chrome, and the address in it is the
// author's statement, like a caption.

const (
	browserBarH   = 58
	browserPillH  = 34
	browserPillX  = 108 // past the traffic lights
	browserPillPR = 22
)

// FrameBrowser returns shot inside a browser window showing url.
func FrameBrowser(shot *image.NRGBA, url string, theme *Theme) (*image.NRGBA, error) {
	m, err := metricsFor()
	if err != nil {
		return nil, err
	}
	ui := theme.UI
	b := shot.Bounds()
	w := max(b.Dx(), 360)
	win := image.Rect(chromeMargin, chromeMargin, chromeMargin+w, chromeMargin+browserBarH+b.Dy())
	out := image.NewNRGBA(image.Rect(0, 0, win.Max.X+chromeMargin, win.Max.Y+chromeMargin))
	fillRect(out, out.Rect, ui.ChromeBg)
	// The bar: the window's dots, then the address in a pill.
	bar := image.Rect(win.Min.X, win.Min.Y, win.Max.X, win.Min.Y+browserBarH)
	fillRect(out, bar, ui.TabBarBg)
	fillRect(out, image.Rect(bar.Min.X, bar.Max.Y-1, bar.Max.X, bar.Max.Y), ui.TabBorder)
	cy := bar.Min.Y + browserBarH/2
	for i, c := range []color.NRGBA{rgb(0xff, 0x5f, 0x57), rgb(0xfe, 0xbc, 0x2e), rgb(0x28, 0xc8, 0x40)} {
		drawCircle(out, bar.Min.X+windowDotInset+i*(windowDotR*2+windowDotGap)+windowDotR, cy, windowDotR, c)
	}
	pr := image.Rect(bar.Min.X+browserPillX, cy-browserPillH/2, bar.Max.X-browserPillPR, cy+browserPillH/2)
	pill(imgPainter{out}, pr, browserPillH/2, mix(ui.TabBarBg, ui.Bg, 0.75), ui.TabBorder, 1, 1, 1)
	// The address: the host strong, the scheme and the path muted, as a
	// browser shows it; cut at the end when it is longer than the pill.
	scheme, rest := "", url
	if i := strings.Index(url, "://"); i >= 0 {
		scheme, rest = url[:i+3], url[i+3:]
	}
	host, path := rest, ""
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		host, path = rest[:i], rest[i:]
	}
	room := pr.Dx() - 2*16
	// The path loses runes from its end, down to the ellipsis alone.
	full := []rune(path)
	for n := len(full) - 1; n >= 0 && textWidth(m.uiFace, scheme+host+path) > room; n-- {
		path = string(full[:n]) + "…"
	}
	if textWidth(m.uiFace, scheme+host+path) > room {
		// Still too long: the host keeps its end, the registrable part.
		host = ellipsizeLeft(m.uiFace, host, max(0, room-textWidth(m.uiFace, scheme+path)))
	}
	strong, muted := strongText(ui.TabBarBg), ui.LineNumFg
	x, base := pr.Min.X+16, m.baselineUI(pr.Min.Y, browserPillH)
	for _, part := range []struct {
		s string
		c color.NRGBA
	}{{scheme, muted}, {host, strong}, {path, muted}} {
		drawString(out, m.uiFace, part.s, x, base, part.c)
		x += textWidth(m.uiFace, part.s)
	}
	// The page, as it is; a shot narrower than the least window is centred.
	page := image.Rect(win.Min.X, bar.Max.Y, win.Max.X, win.Max.Y)
	fillRect(out, page, ui.Bg)
	at := image.Pt(page.Min.X+(w-b.Dx())/2, page.Min.Y)
	draw.Draw(out, image.Rectangle{Min: at, Max: at.Add(b.Size())}, shot, b.Min, draw.Src)
	drawShadow(out, win, shadowK(ui))
	roundCorners(out, win, chromeRadius, func(x, y int) color.NRGBA {
		return mix(ui.ChromeBg, rgb(0, 0, 0), shadowAlphaAt(win, x, y)*shadowK(ui))
	}, ui.TabBorder)
	return out, nil
}
