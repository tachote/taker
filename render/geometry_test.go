package render

import (
	"image"
	"strings"
	"testing"

	"github.com/tachote/taker/highlight"
)

func snapVariants(t *testing.T) ([3]*image.NRGBA, *Geometry) {
	t.Helper()
	src := "def login(user, password):\n    token = \"sk_live_ABCDEFGH12345678\"\n    q = \"SELECT * FROM users WHERE name = '\" + user + \"'\"\n    cursor.execute(q)\n    return token\n"
	lines, err := highlight.Tokenize(src, "python", "x.py", DefaultTheme.Chroma)
	if err != nil {
		t.Fatal(err)
	}
	var out [3]*image.NRGBA
	geo := &Geometry{}
	for v := VariantFinal; v <= VariantBlank; v++ {
		cfg := &Config{
			Lines: lines, Title: "x.py", Theme: DefaultTheme, noWarn: true,
			HighlightLines: highlight.Marks{4: {{Start: 5, End: 18}}},
			RedactRegions:  highlight.Marks{2: {{Start: 14, End: 38}}},
			RedactAsked:    true, WindowChrome: true, Shadow: true, Caption: "SQL injection",
			Variant: v,
		}
		if v == VariantFinal {
			cfg.Geometry = geo
		}
		img, err := Render(cfg)
		if err != nil {
			t.Fatal(err)
		}
		out[v] = img
	}
	return out, geo
}

func httpVariants(t *testing.T) ([3]*image.NRGBA, *Geometry) {
	t.Helper()
	req := "POST /login HTTP/1.1\nHost: example.test\nContent-Type: application/x-www-form-urlencoded\n\nuser=admin&password=hunter2hunter2"
	res := "HTTP/1.1 200 OK\nContent-Type: application/json\n\n{\"token\": \"abc\", \"role\": \"admin\"}"
	var out [3]*image.NRGBA
	geo := &Geometry{}
	for v := VariantFinal; v <= VariantBlank; v++ {
		cfg := &HTTPConfig{
			Request: req, Response: res, Mark: []string{`"role": "admin"`},
			Redact: []string{"hunter2hunter2"}, RedactAsked: true, Caption: "admin token",
			Variant: v,
		}
		if v == VariantFinal {
			cfg.Geometry = geo
		}
		img, err := RenderHTTP(cfg)
		if err != nil {
			t.Fatal(err)
		}
		out[v] = img
	}
	return out, geo
}

// The variants of one render have the same size, agree on every pixel
// outside the rows, and NoMarks differs from Final only where marks are.
func TestVariantsDifferOnlyInsideRows(t *testing.T) {
	for name, build := range map[string]func(*testing.T) ([3]*image.NRGBA, *Geometry){"snap": snapVariants, "http": httpVariants} {
		t.Run(name, func(t *testing.T) {
			imgs, geo := build(t)
			if len(geo.Rows) == 0 || len(geo.Marks) == 0 {
				t.Fatalf("geometry has %d rows and %d marks", len(geo.Rows), len(geo.Marks))
			}
			b := imgs[0].Rect
			for v, img := range imgs {
				if img.Rect != b {
					t.Fatalf("variant %d is %v, want %v", v, img.Rect, b)
				}
			}
			inRow := func(x, y int) bool {
				for _, r := range geo.Rows {
					if (image.Point{x, y}).In(r.Rect) {
						return true
					}
				}
				return false
			}
			inMark := func(x, y int) bool {
				for _, m := range geo.Marks {
					if (image.Point{x, y}).In(m.Rect) {
						return true
					}
				}
				return false
			}
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					f, n, e := imgs[0].NRGBAAt(x, y), imgs[1].NRGBAAt(x, y), imgs[2].NRGBAAt(x, y)
					if !inRow(x, y) && (f != n || f != e) {
						t.Fatalf("pixel (%d,%d) outside every row differs between variants", x, y)
					}
					if f != n && !inMark(x, y) && !inGutterOfMarkedRow(geo, x, y) && !inPreciseMarkRowContext(geo, x, y) {
						t.Fatalf("pixel (%d,%d) differs between Final and NoMarks away from any mark", x, y)
					}
				}
			}
			for _, m := range geo.Marks {
				ok := false
				for _, r := range geo.Rows {
					if m.Rect.In(r.Rect) || m.Rect.Overlaps(r.Rect) {
						ok = true
					}
				}
				if !ok {
					t.Errorf("mark %v lies in no row", m.Rect)
				}
			}
		})
	}
}

// inPreciseMarkRowContext is the full-row wash a precise column mark carries:
// subtle context across the row, while the column box owns the strong mark.
func inPreciseMarkRowContext(geo *Geometry, x, y int) bool {
	for _, r := range geo.Rows {
		if !(image.Point{x, y}).In(r.Rect) {
			continue
		}
		for _, m := range geo.Marks {
			if !m.Line && m.Rect.Overlaps(r.Rect) {
				return true
			}
		}
	}
	return false
}

// inGutterOfMarkedRow: a marked line's number changes colour in Final.
func inGutterOfMarkedRow(geo *Geometry, x, y int) bool {
	for _, r := range geo.Rows {
		if !(image.Point{x, y}).In(r.Rect) || x >= r.TextX {
			continue
		}
		for _, m := range geo.Marks {
			if m.Rect.Overlaps(r.Rect) {
				return true
			}
		}
	}
	return false
}

// Geometry lands in output coordinates: the response pane's rows start past
// the splitter, row text sits where the stops say, and Blank is empty there.
func TestGeometryCoordinates(t *testing.T) {
	imgs, geo := httpVariants(t)
	if len(geo.Panels) != 2 || geo.Panels[0].Name != "Request" || geo.Panels[1].Name != "Response" {
		t.Fatalf("panels = %+v", geo.Panels)
	}
	if geo.Panels[1].Rect.Min.X <= geo.Panels[0].Rect.Max.X {
		t.Errorf("response pane %v does not start right of the request %v", geo.Panels[1].Rect, geo.Panels[0].Rect)
	}
	var reqRows, resRows int
	for _, r := range geo.Rows {
		p := geo.Panels[r.Panel]
		if !r.Rect.In(p.Rect) {
			t.Errorf("row %+v is outside its panel %v", r.Rect, p.Rect)
		}
		if r.Panel == 0 {
			reqRows++
		} else {
			resRows++
		}
		if r.Gap || r.Cells() == 0 {
			continue
		}
		// Some ink between TextX and the last stop in Final, none in Blank.
		ink := false
		for y := r.Rect.Min.Y; y < r.Rect.Max.Y && !ink; y++ {
			for x := r.TextX; x < r.Stops[r.Cells()-1]; x++ {
				if imgs[0].NRGBAAt(x, y) != imgs[2].NRGBAAt(x, y) {
					ink = true
					break
				}
			}
		}
		if !ink {
			t.Errorf("row %v line %d shows nothing between its stops", r.Rect, r.Line)
		}
	}
	if reqRows != 5 || resRows != 4 {
		t.Errorf("%d request rows and %d response rows, want 5 and 4", reqRows, resRows)
	}
	if !strings.HasPrefix(geo.Panels[0].Name, "Req") || geo.Panels[1].TitleBand.Empty() {
		t.Error("the response pane has no title band")
	}

	snaps, sg := snapVariants(t)
	if len(sg.Panels) != 1 || sg.Panels[0].Rect.Min == (image.Point{}) {
		t.Errorf("snap panel %v is not offset into the window", sg.Panels)
	}
	if sg.Gutter.Empty() || !sg.Gutter.In(snaps[0].Rect) {
		t.Errorf("snap gutter %v", sg.Gutter)
	}
}

// TestGeometryInkAndRedactions checks the cells a callout must keep off: a
// space cell draws nothing over the Blank render (unless a box covers it),
// and each redaction is a solid black box in Final.
func TestGeometryInkAndRedactions(t *testing.T) {
	for name, mk := range map[string]func(*testing.T) ([3]*image.NRGBA, *Geometry){"snap": snapVariants, "http": httpVariants} {
		imgs, geo := mk(t)
		if len(geo.Redactions) == 0 {
			t.Fatalf("%s: no redaction recorded", name)
		}
		for _, box := range geo.Redactions {
			black, total := 0, 0
			for y := box.Min.Y; y < box.Max.Y; y++ {
				for x := box.Min.X; x < box.Max.X; x++ {
					c := imgs[0].NRGBAAt(x, y)
					total++
					if c.A != 0xff || c.R > 90 || c.G > 90 || c.B > 90 {
						t.Fatalf("%s: redaction %v is not opaque dark masking at %d,%d: %v", name, box, x, y, c)
					}
					if c.R == 0 && c.G == 0 && c.B == 0 {
						black++
					}
				}
			}
			if black*2 <= total {
				t.Fatalf("%s: redaction %v has only %d/%d pure-black pixels", name, box, black, total)
			}
		}
		inks := 0
		for _, r := range geo.Rows {
			if len(r.Ink) != r.Cells() {
				t.Fatalf("%s: row %v has %d ink flags for %d cells", name, r.Rect, len(r.Ink), r.Cells())
			}
			for i, ink := range r.Ink {
				c := r.Cell(i)
				covered := false
				for _, box := range geo.Redactions {
					covered = covered || c.Overlaps(box)
				}
				if ink {
					inks++
				}
				if ink || covered {
					continue
				}
				for y := c.Min.Y; y < c.Max.Y; y++ {
					for x := c.Min.X; x < c.Max.X; x++ {
						if imgs[1].NRGBAAt(x, y) != imgs[2].NRGBAAt(x, y) {
							t.Fatalf("%s: space cell %d of line %d draws at %d,%d", name, i, r.Line, x, y)
						}
					}
				}
			}
		}
		if inks == 0 {
			t.Fatalf("%s: no ink cell", name)
		}
	}
}
