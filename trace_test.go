package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const tracePy = `def build(customer_id, table="cards"):
    where = "customer_id = '" + customer_id + "'"
    print("noise on stdout")
    return "SELECT * FROM " + table + " WHERE " + where


def get_cards(customer_id):
    customer_id = customer_id.strip()
    query = build(customer_id)
    return len(query)


def forever():
    while True:
        pass
`

// taker trace runs the call and writes a snap step: the lines in the order
// they ran (into the callee and back), each with the values it found new
// or changed; what the code prints is not in the document; and the step
// plays in a flow as it is.
func TestTraceCommand(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3 on PATH")
	}
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"cards.py": tracePy})
	code, stdout, stderr := runTaker(t, dir, "trace", "cards.py", "--call", `get_cards(" 42 ")`)
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	var doc struct {
		Result string `json:"result"`
		Stops  int    `json:"stops"`
		Step   struct {
			Kind, File, Lines string
			Say               []struct {
				Line int      `json:"line"`
				Vars []string `json:"vars"`
			} `json:"say"`
		} `json:"step"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("stdout is not the step: %v\n%s", err, stdout)
	}
	var lines []int
	for _, s := range doc.Step.Say {
		lines = append(lines, s.Line)
	}
	if got := jsonInts(lines); got != "[8,9,2,3,4,10]" {
		t.Errorf("lines ran: %s", got)
	}
	if doc.Step.Kind != "snap" || doc.Step.File != "cards.py" || doc.Step.Lines != "2-10" || doc.Result == "" {
		t.Errorf("step %+v result %q", doc.Step, doc.Result)
	}
	if v := doc.Step.Say[1].Vars; len(v) != 1 || v[0] != "customer_id = '42'" {
		t.Errorf("the stop after strip() shows %q", v)
	}
	if v := doc.Step.Say[3].Vars; len(v) != 1 || !strings.HasPrefix(v[0], `where = "customer_id = '42'"`) {
		t.Errorf("the stop after where shows %q", v)
	}
	// The step plays as written.
	spec, _ := json.Marshal(map[string]any{"steps": []any{json.RawMessage(mustJSON(t, stdout, "step"))}})
	if err := os.WriteFile(filepath.Join(dir, "flow.json"), spec, 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := runTaker(t, dir, "flow", "--spec", "flow.json", "-o", "t.gif", "--dry-run", "--json"); code != 0 {
		t.Fatalf("the traced step does not play: exit %d\n%s%s", code, out, errOut)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"trace", "cards.py", "--call", "missing()"}, "the call failed"},
		{[]string{"trace", "cards.py", "--call", "len('x')"}, "ran no line of cards.py"},
		{[]string{"trace", "cards.py", "--call", "forever()", "--timeout", "1"}, "did not finish in 1 s"},
		{[]string{"trace", "cards.py", "--call", "get_cards('1')", "--max", "0"}, "--max must be 1 to 200"},
		{[]string{"trace", "notes.txt", "--call", "x()"}, "taker trace runs Python"},
	} {
		code, stdout, _ := runTaker(t, dir, append(tc.args, "--json")...)
		if rep := decodeReport(t, stdout); code == 0 || rep.Error == nil || !strings.Contains(rep.Error.Message, tc.want) {
			t.Errorf("%v: exit %d, %+v", tc.args, code, rep.Error)
		}
	}
}

func jsonInts(v []int) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func mustJSON(t *testing.T, doc, key string) []byte {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(doc), &m); err != nil {
		t.Fatal(err)
	}
	return m[key]
}
