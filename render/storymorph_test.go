package render

import (
	"image"
	"testing"

	"github.com/tachote/taker/highlight"
)

// morphStep is a snap step of src.
func morphStep(t *testing.T, src string) StoryStep {
	t.Helper()
	lines, err := highlight.Tokenize(src, "python", "cards.py", DefaultTheme.Chroma)
	if err != nil {
		t.Fatal(err)
	}
	var out [3]*image.NRGBA
	geo := &Geometry{}
	for v := VariantFinal; v <= VariantBlank; v++ {
		cfg := &Config{Lines: lines, Title: "cards.py", Theme: DefaultTheme, noWarn: true, Variant: v}
		if v == VariantFinal {
			cfg.Geometry = geo
		}
		img, err := Render(cfg)
		if err != nil {
			t.Fatal(err)
		}
		out[v] = img
	}
	return StoryStep{Label: "Code", Final: out[0], NoMarks: out[1], Blank: out[2], Geo: geo, Animate: AnimReveal, Beats: []string{"The code."}}
}

// A morph pairs the lines two versions share and leaves the rest to fade:
// at its end every row of the new version is in its place, from the new
// render; the step it walks into opens with its rows shown; and a walk
// that is no morph (the first step, a slide) stays a fade.
func TestMorphBetweenVersions(t *testing.T) {
	before := "def get(db, cid):\n    table = \"cards\"\n    q = \"SELECT * FROM \" + table + \" WHERE id = '\" + cid + \"'\"\n    return db.execute(q)\n"
	after := "def get(db, cid):\n    if not cid.isdigit():\n        raise ValueError(cid)\n    table = \"cards\"\n    q = \"SELECT * FROM \" + table + \" WHERE id = ?\"\n    return db.execute(q, (cid,))\n"
	a, b := morphStep(t, before), morphStep(t, after)
	b.Morph = true
	cfg := &StoryConfig{Steps: []StoryStep{a, b}, Theme: DefaultTheme, Speed: 4, HoldMS: 200, LastHoldMS: 200, Transition: TransitionFade}
	s, err := newStory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	sa, sb := s.steps[0], s.steps[1]
	if !s.morphs(sa, sb, 1) || s.morphs(sb, sa, -1) || s.morphs(nil, sa, 1) || s.carries(sa, sb, 1) {
		t.Fatal("the walk from the first version to the second must be a morph, and only that one")
	}
	rows := morphRows(sa, sb)
	stay, gone, come := 0, 0, 0
	for _, r := range rows {
		switch {
		case r.from.Empty():
			come++
		case r.to.Empty():
			gone++
		default:
			stay++
		}
	}
	// "def get", "table =" stay; q and return changed; the two guard lines are new.
	if stay != 2 || gone != 2 || come != 4 {
		t.Fatalf("rows: %d stay, %d go, %d come; want 2, 2, 4", stay, gone, come)
	}
	// At the end of the walk the frame holds the new version's rows.
	fr := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, s.lay.Height))
	s.drawMorph(fr, sa, sb, rows, 1)
	for _, r := range rows {
		if r.to.Empty() {
			continue
		}
		p := r.to.Min.Add(image.Pt(r.srcRect.Dx()/3, flowBandH+r.srcRect.Dy()/2))
		if got, want := fr.NRGBAAt(p.X, p.Y), sb.NoMarks.NRGBAAt(r.srcRect.Min.X+r.srcRect.Dx()/3, r.srcRect.Min.Y+r.srcRect.Dy()/2); got != want {
			t.Fatalf("row at %v: %v, the new render has %v", r.to, got, want)
		}
	}
	// The step opens with its rows in place: no second reveal.
	if c := sb.phases[0].motion(0); c.done != len(sb.order) {
		t.Errorf("the morphed step opens with %d of %d rows", c.done, len(sb.order))
	}
	if _, err := RenderStory(cfg); err != nil {
		t.Fatal(err)
	}
	slide := *cfg
	slide.Transition = TransitionSlide
	if s2, err := newStory(&slide); err != nil || s2.morphs(s2.steps[0], s2.steps[1], 1) {
		t.Errorf("a slide is a morph: %v", err)
	}
}
