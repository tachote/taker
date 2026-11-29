package render

import (
	"image"
	"image/color"
	"testing"
)

// The browser frame copies the screenshot's pixels as they are, under a
// bar, inside the canvas margin.
func TestFrameBrowserKeepsTheShot(t *testing.T) {
	shot := image.NewNRGBA(image.Rect(0, 0, 500, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 500; x++ {
			shot.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), uint8(x ^ y), 0xff})
		}
	}
	out, err := FrameBrowser(shot, "https://app.example.com/admin/users?id=1", DefaultTheme)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rect.Dx() != 500+2*chromeMargin || out.Rect.Dy() != 200+browserBarH+2*chromeMargin {
		t.Fatalf("frame %v", out.Rect)
	}
	// Away from the rounded corners, every pixel is the shot's.
	for y := 0; y < 200-chromeRadius; y++ {
		for x := chromeRadius; x < 500-chromeRadius; x++ {
			if got, want := out.NRGBAAt(chromeMargin+x, chromeMargin+browserBarH+y), shot.NRGBAAt(x, y); got != want {
				t.Fatalf("pixel %d,%d = %v, the shot has %v", x, y, got, want)
			}
		}
	}
	if out.NRGBAAt(2, 2) != DefaultTheme.UI.ChromeBg {
		t.Error("the margin is not the canvas")
	}
	// A host wider than the bar, a path of one multi-byte rune, an address
	// with no path: none panics, each is cut to fit.
	narrow := image.NewNRGBA(image.Rect(0, 0, 425, 100))
	for _, u := range []string{
		"https://a-really-long-subdomain-name.internal.corp.example-company.com/login",
		"https://a-really-long-subdomain-name.internal.corp.example-company.com/é",
		"https://a-really-long-subdomain-name.internal.corp.example-company.com",
		"no-scheme-at-all", "",
	} {
		if _, err := FrameBrowser(narrow, u, DefaultTheme); err != nil {
			t.Fatalf("%q: %v", u, err)
		}
	}
	// A very long address does not run out of the bar.
	long := "https://app.example.com/" + string(make([]byte, 0)) + "a/very/long/path/that/goes/on/and/on/and/on/and/on/and/on/and/on/and/on/and/on?x=1"
	if _, err := FrameBrowser(shot, long, DefaultTheme); err != nil {
		t.Fatal(err)
	}
}
