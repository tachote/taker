package main

import (
	"image"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/tachote/taker/render"
)

// redactCheck is what a render was asked to hide, kept so the drawn image
// can be checked against it once it exists.
type redactCheck struct {
	lits []string
	res  []*regexp.Regexp
	keep int
}

func newRedactCheck(lits []string, res []*regexp.Regexp, keep int) *redactCheck {
	c := &redactCheck{res: res, keep: keep}
	for _, l := range lits {
		for _, v := range []string{l, normalizeNeedle(l)} {
			if v == "" || !utf8.ValidString(v) {
				continue
			}
			// The drawn text has its tabs expanded: a tab in a needle is
			// a run of spaces there, as the finder reads it.
			if strings.Contains(v, "\t") {
				parts := strings.Split(v, "\t")
				for i, p := range parts {
					parts[i] = regexp.QuoteMeta(p)
				}
				c.res = append(c.res, regexp.MustCompile(strings.Join(parts, " +")))
				continue
			}
			c.lits = append(c.lits, v)
		}
	}
	return c
}

// selfCheck is the fail-closed check of a finished render: it finds every
// needle and pattern again in the text the rows draw, line by line as the
// renderer matches them, and counts the matches whose characters are not
// all under a redaction box. The first keep characters of a match are left
// readable on purpose and not checked; nor are spaces, which draw nothing.
// It shares no code with the matching that placed the boxes, so a bug
// there shows here as a match with no box.
func (c *redactCheck) selfCheck(geo *render.Geometry) (missed, total int) {
	if c == nil || geo == nil || len(c.lits)+len(c.res) == 0 {
		return 0, 0
	}
	type cell struct {
		row *render.RowGeom
		k   int
	}
	covered := func(r *render.RowGeom, k int) bool {
		x0 := r.TextX
		if k > 0 {
			x0 = r.Stops[k-1]
		}
		p := image.Pt((x0+r.Stops[k])/2, (r.Rect.Min.Y+r.Rect.Max.Y)/2)
		for _, b := range geo.Redactions {
			if p.In(b) {
				return true
			}
		}
		return false
	}
	// A wrapped line is its rows joined: the renderer matched the whole
	// line before it wrapped it.
	var text []rune
	var cells []cell
	check := func() {
		if len(text) == 0 {
			return
		}
		s := string(text)
		// Byte offset to rune index.
		idx := make([]int, len(s)+1)
		n := 0
		for i := range s {
			idx[i] = n
			n++
		}
		idx[len(s)] = n
		hit := func(a, b int) {
			ra, rb := idx[a], idx[b]
			if rb-ra <= c.keep {
				return
			}
			total++
			for k := ra + c.keep; k < rb; k++ {
				ce := cells[k]
				if ce.row.Ink[ce.k] && !covered(ce.row, ce.k) {
					missed++
					return
				}
			}
		}
		for _, l := range c.lits {
			for off := 0; ; {
				j := strings.Index(s[off:], l)
				if j < 0 {
					break
				}
				hit(off+j, off+j+len(l))
				off += j + len(l)
			}
		}
		for _, re := range c.res {
			for _, m := range re.FindAllStringIndex(s, -1) {
				if m[0] < m[1] {
					hit(m[0], m[1])
				}
			}
		}
		text, cells = text[:0], cells[:0]
	}
	for i := range geo.Rows {
		r := &geo.Rows[i]
		if r.Gap || !r.Continuation {
			check()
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
	check()
	return missed, total
}

// withGeometry makes sure a render records its layout, which the image does
// not depend on: a PNG command gets a geometry of its own for the check,
// and done takes it off the config again. A flow's own geometry is kept.
func withGeometry(slot **render.Geometry) (geo *render.Geometry, done func()) {
	if *slot != nil {
		return *slot, func() {}
	}
	geo = &render.Geometry{}
	*slot = geo
	return geo, func() { *slot = nil }
}

// redactSelfCheck refuses an image in which a needle or a pattern shows
// outside every box: nothing is written, and the message names no value.
func redactSelfCheck(rep *reporter, c *redactCheck, geo *render.Geometry) int {
	missed, total := c.selfCheck(geo)
	if missed == 0 {
		return 0
	}
	return rep.fail(exitFail, kindOutput, "redaction self-check failed: %d of %d match(es) of redact or redact-re are drawn outside a box; no output written", missed, total)
}
