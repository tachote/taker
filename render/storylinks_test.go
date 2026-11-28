package render

import (
	"image"
	"testing"
)

// linkRow is a row of 10 px cells holding text.
func linkRow(y int, text string, cont bool, panel int) RowGeom {
	r := RowGeom{Rect: image.Rect(0, y, 400, y+20), CellW: 10, Text: text, Line: 1, Continuation: cont, Panel: panel}
	for i := range []rune(text) {
		r.Stops = append(r.Stops, (i+1)*10)
		r.Ink = append(r.Ink, true)
	}
	return r
}

// A value is found on one row or across the rows of a wrapped line; one
// under a box, or split across two lines or two panels, is not.
func TestFindText(t *testing.T) {
	g := &Geometry{
		Rows: []RowGeom{
			linkRow(0, "tok=AB12CD", false, 0),
			linkRow(20, "34EF end", true, 0), // wraps "AB12CD34EF"
			linkRow(40, "AB12CD34EF", false, 0),
			linkRow(60, "xAB12CD34EF", false, 0), // under a box below
			linkRow(80, "AB12CD", false, 0),
			linkRow(100, "34EF", false, 0), // another line: no match
			linkRow(120, "AB12C", false, 0),
			linkRow(140, "D34EF", true, 1), // another panel: no match
		},
		Redactions: []image.Rectangle{image.Rect(30, 60, 50, 80)},
	}
	spans, rows := g.FindText("AB12CD34EF")
	if len(spans) != 2 {
		t.Fatalf("%d places: %v", len(spans), spans)
	}
	if len(spans[0]) != 2 || spans[0][0] != image.Rect(40, 0, 100, 20) || spans[0][1] != image.Rect(0, 20, 40, 40) || rows[0][0] != 0 || rows[0][1] != 1 {
		t.Errorf("wrapped: %v rows %v", spans[0], rows[0])
	}
	if len(spans[1]) != 1 || spans[1][0] != image.Rect(0, 40, 100, 60) || rows[1][0] != 2 {
		t.Errorf("one row: %v rows %v", spans[1], rows[1])
	}
}
