package main

import (
	"image"
	"regexp"
	"testing"

	"github.com/tachote/taker/render"
)

// Names go by first appearance, never by the value; a part of a named
// value is that value.
func TestRedactTagsOrder(t *testing.T) {
	var tg redactTags
	for _, tc := range []struct {
		v    string
		want string
	}{{"zz-second-zz", "S1"}, {"aa-first-aa", "S2"}, {"zz-second-zz", "S1"}, {"second", "S1"}, {"aa-first-aa-and-more", "S2"}} {
		if got := tg.name(tc.v); got != tc.want {
			t.Errorf("%q: %s, want %s", tc.v, got, tc.want)
		}
	}
}

// row is a one-panel row of 10 px cells holding text.
func row(y int, text string, cont bool) render.RowGeom {
	r := render.RowGeom{Rect: image.Rect(0, y, 400, y+20), TextX: 0, CellW: 10, Text: text, Line: 1, Continuation: cont}
	for i, ru := range []rune(text) {
		r.Stops = append(r.Stops, (i+1)*10)
		r.Ink = append(r.Ink, ru != ' ')
	}
	return r
}

// A box hides the match whose characters it covers; a value wrapped over
// two rows is one value in both boxes, and a box past the kept prefix
// still names the whole match.
func TestBoxValues(t *testing.T) {
	geo := &render.Geometry{
		Rows: []render.RowGeom{row(0, "key=sk_live_ABCDEF", false), row(20, "tok_1234 tok_", false), row(40, "9876 end", true)},
		Redactions: []image.Rectangle{
			image.Rect(120, 0, 180, 20), // "ABCDEF", the kept "sk_live_" before it
			image.Rect(0, 20, 80, 40),   // "tok_1234"
			image.Rect(90, 20, 130, 40), // "tok_" at the row's end...
			image.Rect(0, 40, 40, 60),   // ...and "9876" on the next
		},
	}
	c := &redactCheck{lits: []string{"sk_live_ABCDEF"}, res: []*regexp.Regexp{regexp.MustCompile(`tok_[0-9]{4}`)}, keep: 8}
	got := boxValues(geo, c)
	want := []string{"sk_live_ABCDEF", "tok_1234", "tok_9876", "tok_9876"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("box %d hides %q, want %q", i, got[i], want[i])
		}
	}
	var tg redactTags
	tags := tg.tagBoxes(geo, got)
	if tags[0].Tag != "S1" || tags[1].Tag != "S2" || tags[2].Tag != "S3" || tags[3].Tag != "S3" || tags[3].Rect != geo.Redactions[3] {
		t.Errorf("tags %+v", tags)
	}
}

// A tag named before, written as a word, is drawn as its box; an unknown
// tag or a longer word stays text.
func TestBeatTagWords(t *testing.T) {
	rep := newReporter("", "flow")
	rep.secrets = []string{"sk_live_ABCDEF"}
	var tg redactTags
	tg.name("tok_1234")
	got := tg.beat(rep, "send sk_live_ABCDEF, then S1 (S2) again; S3, S1a and AS1 stay")
	box := string(render.RedactRune)
	want := "send " + box + string(render.TagRune(2)) + ", then " + box + string(render.TagRune(1)) + " (" + box + string(render.TagRune(2)) + ") again; S3, S1a and AS1 stay"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}
