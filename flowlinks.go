package main

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/tachote/taker/render"
)

// linkValueRe finds a value worth linking: a run of token characters, at
// least 16 long, with "=" only as trailing padding, so a form field's
// name stays out of it.
var linkValueRe = regexp.MustCompile(`[A-Za-z0-9._~+/-]{16,}=*`)

// maxLinks is how many values a flow links; past that, the underlines
// would be noise.
const maxLinks = 3

// linkValues finds the long values a step shows and a later step draws
// again — a token returned, then sent — and records where each is drawn,
// so the story underlines it in both and the later step says where it
// came from. A value needs a letter and a digit (a header name or a
// content type is not one), must not be redacted (its box and tag say it
// already), and links only forward.
func linkValues(rep *reporter, steps []render.StoryStep, reports []FlowStep) {
	first := map[string]int{} // value → the step that first draws it
	type link struct {
		v        string
		from, to int
	}
	var links []link
	linked := map[link]bool{}
	for i := range steps {
		g := steps[i].Geo
		if g == nil {
			continue
		}
		for _, line := range geoLines(g) {
			for _, v := range linkValueRe.FindAllString(line, -1) {
				if !strings.ContainsFunc(v, unicode.IsDigit) || !strings.ContainsFunc(v, unicode.IsLetter) || rep.scrub(v) != v {
					continue
				}
				j, ok := first[v]
				switch {
				case !ok:
					first[v] = i
				case j < i && !linked[link{v, j, i}] && len(links) < maxLinks:
					linked[link{v, j, i}] = true
					links = append(links, link{v, j, i})
				}
			}
		}
	}
	// The stage each step starts at, from 1.
	stage := make([]int, len(steps)+1)
	stage[0] = 1
	for i, s := range steps {
		stage[i+1] = stage[i] + max(1, len(s.Labels))
	}
	done := map[[2]int]bool{} // step, first row: a place linked once
	add := func(i int, v string, from int) {
		spans, rows := steps[i].Geo.FindText(v)
		for k := range spans {
			key := [2]int{i, rows[k][0]}
			if done[key] {
				continue
			}
			done[key] = true
			steps[i].Links = append(steps[i].Links, render.ValueLink{Spans: spans[k], Rows: rows[k], From: from})
		}
	}
	for _, l := range links {
		// Both ends drawn in the clear, or no link: a box on either end
		// says it with its tag.
		_, fromRows := steps[l.from].Geo.FindText(l.v)
		if _, toRows := steps[l.to].Geo.FindText(l.v); len(fromRows) == 0 || len(toRows) == 0 {
			continue
		}
		// Where the value first shows: a split step's response is its
		// second stage.
		src := stage[l.from]
		if g := steps[l.from].Geo; len(steps[l.from].Labels) == 2 && g.Panels[g.Rows[fromRows[0][0]].Panel].Name == "Response" {
			src++
		}
		add(l.to, l.v, src)
		add(l.from, l.v, 0)
		if reports[l.to].from == 0 {
			reports[l.to].from = src
		}
	}
}

// geoLines is the text of each drawn line of g: the rows of a wrapped
// line joined, panels apart.
func geoLines(g *render.Geometry) []string {
	var out []string
	var b strings.Builder
	for k, r := range g.Rows {
		if r.Gap || !r.Continuation || (k > 0 && g.Rows[k-1].Panel != r.Panel) {
			if b.Len() > 0 {
				out = append(out, b.String())
			}
			b.Reset()
		}
		if !r.Gap {
			b.WriteString(r.Text)
		}
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}
