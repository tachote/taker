package main

import (
	"image"
	"regexp"
	"strconv"
	"strings"

	"github.com/tachote/taker/render"
)

// redactTags names the values a flow hides S1, S2... in the order they
// first appear: in each step its evidence's boxes, then its beats. A name
// comes from the order alone, never from the value, so it says nothing
// about the value but which boxes hide the same one.
type redactTags struct {
	values []string // values[k-1] is named Sk
}

// id is the k of value v, given the next one if v is new. A value that
// holds a named one, or is held by it, is that one: a beat that quotes
// part of a secret names the secret.
func (t *redactTags) id(v string) int {
	for i, w := range t.values {
		if w == v {
			return i + 1
		}
	}
	for i, w := range t.values {
		if strings.Contains(w, v) || strings.Contains(v, w) {
			return i + 1
		}
	}
	if len(t.values) >= render.MaxTags {
		return 0
	}
	t.values = append(t.values, v)
	return len(t.values)
}

// name is id as "S1", "" when the flow has named too many.
func (t *redactTags) name(v string) string {
	if k := t.id(v); k > 0 {
		return render.TagName(k)
	}
	return ""
}

// beat scrubs a beat as narrationScrubber does, each box followed by the
// rune that names its value. A tag the flow has already named, written as
// a word ("the same token, S2,"), is drawn as that value's box too, so the
// narration shows the box the evidence shows.
func (t *redactTags) beat(rep *reporter, s string) string {
	box := string(render.RedactRune)
	s = rep.scrubEach(s, box, func(v string) string {
		if k := t.id(v); k > 0 {
			return box + string(render.TagRune(k))
		}
		return box
	})
	return tagWordRe.ReplaceAllStringFunc(s, func(w string) string {
		k, err := strconv.Atoi(w[1:])
		if err != nil || k < 1 || k > len(t.values) {
			return w
		}
		return box + string(render.TagRune(k))
	})
}

// tagWordRe finds a tag's name written as a word: "S2", not "S2a" or "AS2".
var tagWordRe = regexp.MustCompile(`\bS[1-9][0-9]*\b`)

// boxValues is the value each redaction box of geo hides, by index in
// geo.Redactions: the needle or pattern match whose characters it covers,
// found again in the drawn rows as the self-check finds it. A box no match
// accounts for hides what it covers.
func boxValues(geo *render.Geometry, c *redactCheck) []string {
	if geo == nil || len(geo.Redactions) == 0 {
		return nil
	}
	out := make([]string, len(geo.Redactions))
	type cell struct {
		row *render.RowGeom
		k   int
	}
	boxAt := func(ce cell) int {
		r := ce.row
		x0 := r.TextX
		if ce.k > 0 {
			x0 = r.Stops[ce.k-1]
		}
		p := image.Pt((x0+r.Stops[ce.k])/2, (r.Rect.Min.Y+r.Rect.Max.Y)/2)
		for j, b := range geo.Redactions {
			if p.In(b) {
				return j
			}
		}
		return -1
	}
	var text []rune
	var cells []cell
	hidden := make([][]rune, len(geo.Redactions))
	flush := func() {
		if len(text) == 0 {
			return
		}
		for k, ce := range cells {
			if j := boxAt(ce); j >= 0 {
				hidden[j] = append(hidden[j], text[k])
			}
		}
		if c != nil {
			s := string(text)
			idx := make([]int, len(s)+1)
			n := 0
			for i := range s {
				idx[i] = n
				n++
			}
			idx[len(s)] = n
			hit := func(a, b int) {
				v := s[a:b]
				for k := idx[a]; k < idx[b]; k++ {
					if j := boxAt(cells[k]); j >= 0 && out[j] == "" {
						out[j] = v
					}
				}
			}
			for _, l := range c.lits {
				for off := 0; ; {
					i := strings.Index(s[off:], l)
					if i < 0 {
						break
					}
					hit(off+i, off+i+len(l))
					off += i + len(l)
				}
			}
			for _, re := range c.res {
				for _, m := range re.FindAllStringIndex(s, -1) {
					if m[0] < m[1] {
						hit(m[0], m[1])
					}
				}
			}
		}
		text, cells = text[:0], cells[:0]
	}
	for i := range geo.Rows {
		r := &geo.Rows[i]
		if r.Gap || !r.Continuation {
			flush()
		}
		if r.Gap {
			continue
		}
		k := 0
		for _, ru := range r.Text {
			if k >= len(r.Stops) {
				break
			}
			text = append(text, ru)
			cells = append(cells, cell{r, k})
			k++
		}
	}
	flush()
	for j := range out {
		if out[j] == "" {
			out[j] = strings.TrimSpace(string(hidden[j]))
		}
	}
	return out
}

// tagBoxes names the boxes of a step's evidence, in the order geo records
// them, and returns them for the story.
func (t *redactTags) tagBoxes(geo *render.Geometry, values []string) []render.BoxTag {
	if geo == nil {
		return nil
	}
	out := make([]render.BoxTag, len(geo.Redactions))
	for j, r := range geo.Redactions {
		out[j] = render.BoxTag{Rect: r}
		if j < len(values) && values[j] != "" {
			out[j].Tag = t.name(values[j])
		}
	}
	return out
}
