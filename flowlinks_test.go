package main

import (
	"strings"
	"testing"

	"github.com/tachote/taker/render"
)

// A token a response returns and a later request sends is linked in both,
// the later one labelled with the stage it came from; a value without a
// digit, a redacted one, or one only a later step shows is not.
func TestLinkValues(t *testing.T) {
	r0 := row(0, `"access_token": "tok_AB12cd34EF56gh78"`, false)
	r0.Panel = 1
	r1 := row(20, `"content": "application-x-www-form-urlencoded"`, false)
	r1.Panel = 1
	r2 := row(40, `"secret": "sk_live_secretvalue123456"`, false)
	r2.Panel = 1
	steps := []render.StoryStep{
		{Labels: []string{"Request", "Response"}, Geo: &render.Geometry{
			Panels: []render.PanelGeom{{Name: "Request"}, {Name: "Response"}},
			Rows:   []render.RowGeom{row(0, "POST /token", false), r0, r1, r2}}},
		{Geo: &render.Geometry{
			Panels: []render.PanelGeom{{Name: "Request"}},
			Rows: []render.RowGeom{row(0, "Authorization: Bearer tok_AB12cd34EF56gh78", false),
				row(20, "X: application-x-www-form-urlencoded sk_live_secretvalue123456", false),
				row(40, "Y: only_here_ZZ9900aa11bb", false)}}},
		{Geo: &render.Geometry{Rows: []render.RowGeom{row(0, "Y: only_here_ZZ9900aa11bb", false)}}},
	}
	reports := make([]FlowStep, len(steps))
	rep := newReporter("", "flow")
	rep.secrets = []string{"sk_live_secretvalue123456"}
	linkValues(rep, steps, reports)
	if len(steps[0].Links) != 1 || steps[0].Links[0].From != 0 || steps[0].Links[0].Rows[0] != 1 {
		t.Errorf("source links %+v", steps[0].Links)
	}
	// Step 2 sends the token (from stage 2, the response) and is where
	// only_here_ first shows.
	if l := steps[1].Links; len(l) != 2 || l[0].From != 2 || l[0].Rows[0] != 0 || l[1].From != 0 || l[1].Rows[0] != 2 || reports[1].from != 2 {
		t.Errorf("step 2 links %+v, from %d", l, reports[1].from)
	}
	// only_here_ shows in steps 2 and 3: linked forward from step 2.
	if len(steps[2].Links) != 1 || steps[2].Links[0].From != 3 || reports[2].from != 3 {
		t.Errorf("step 3 links %+v, from %d", steps[2].Links, reports[2].from)
	}
	stages := flowStages([]FlowStep{{Labels: []string{"Petición", "Respuesta"}, target: "POST /token", status: "200 OK"},
		{Label: "Efecto", target: "GET /admin", status: "200 OK", from: 2}}, "es")
	if got := stages[2].caption; !strings.HasPrefix(got, "Paso 3 Efecto (GET /admin, 200 OK, valor del paso 2)") {
		t.Errorf("caption %q", got)
	}
}
