package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// TraceCmd runs a Python call under a tracer and writes the code step of a
// flow from what happened: the lines the call ran, in order, and the
// values each one left. The values are read from the run, not typed. Like
// taker exec it runs what the caller names, once, on this machine; a flow
// spec still runs nothing.
type TraceCmd struct {
	File    string `arg:"" required:"" help:"The Python file that defines what is called."`
	Call    string `name:"call" required:"" help:"The call to trace, as Python: 'get_cards(\"42\")'. It is evaluated in the file's own namespace."`
	Max     int    `name:"max" default:"30" help:"Most stops to record (1 to 200); a loop is cut there."`
	Python  string `name:"python" default:"python3" help:"The interpreter to run."`
	Timeout int    `name:"timeout" default:"20" help:"Seconds before the run is killed (1 to 600)."`
	Output  string `short:"o" default:"-" help:"Where to write the step (JSON); '-' is stdout."`
	JSON    bool   `name:"json" help:"Write a machine-readable report to stdout on failure. The step itself is always JSON."`
	TOON    bool   `name:"toon" help:"Write a failure report as TOON."`
}

// pyTracer records, for each line the call runs in the traced file, the
// locals that are new or changed since the frame's last stop: what a
// debugger's watch shows on arriving at that line.
const pyTracer = `
import json, os, runpy, sys
path, call, limit = sys.argv[1], sys.argv[2], int(sys.argv[3])
src = os.path.abspath(path)
sys.path.insert(0, os.path.dirname(src))
sys.argv = [path]
sys.stdout = sys.stderr  # what the traced code prints is not the trace
g = runpy.run_path(path, run_name="__taker_trace__")
stops, last = [], {}
def short(v):
    try:
        r = repr(v)
    except Exception:
        r = "<unprintable>"
    r = " ".join(r.split())
    return r if len(r) <= 160 else r[:157] + "..."
def tracer(frame, event, arg):
    if os.path.abspath(frame.f_code.co_filename) != src:
        return None
    if event == "line" and len(stops) < limit:
        cur = {k: short(v) for k, v in frame.f_locals.items() if k.isidentifier() and not k.startswith("__")}
        prev = last.get(id(frame), {})
        changed = [k + " = " + v for k, v in cur.items() if prev.get(k) != v]
        last[id(frame)] = cur
        stop = {"line": frame.f_lineno}
        if changed:
            stop["vars"] = changed
        stops.append(stop)
    return tracer
sys.settrace(tracer)
try:
    result = eval(call, g)
finally:
    sys.settrace(None)
json.dump({"stops": stops, "result": short(result), "cut": len(stops) >= limit}, sys.__stdout__)
`

type traceRun struct {
	Stops []struct {
		Line int      `json:"line"`
		Vars []string `json:"vars,omitempty"`
	} `json:"stops"`
	Result string `json:"result"`
	Cut    bool   `json:"cut"`
}

// traceStep is the snap step a trace becomes: every stop a silent beat
// with its line and values, for the author to give words to.
func traceStep(file string, run *traceRun) map[string]any {
	lo, hi := 0, 0
	say := []any{}
	for _, s := range run.Stops {
		if lo == 0 || s.Line < lo {
			lo = s.Line
		}
		hi = max(hi, s.Line)
		beat := map[string]any{"text": "", "line": s.Line}
		if len(s.Vars) > 0 {
			beat["vars"] = s.Vars
		}
		say = append(say, beat)
	}
	return map[string]any{
		"label": "Code", "kind": "snap", "file": file,
		"lines": fmt.Sprintf("%d-%d", lo, hi), "say": say,
	}
}

func runTrace(cmd *TraceCmd, rep *reporter) int {
	if cmd.Max < 1 || cmd.Max > 200 {
		return rep.fail(exitUsage, kindUsage, "--max must be 1 to 200, got %d", cmd.Max)
	}
	if cmd.Timeout < 1 || cmd.Timeout > 600 {
		return rep.fail(exitUsage, kindUsage, "--timeout must be 1 to 600 seconds, got %d", cmd.Timeout)
	}
	if !strings.EqualFold(filepath.Ext(cmd.File), ".py") {
		return rep.fail(exitUsage, kindUsage, "taker trace runs Python; %s is not a .py file (write the stops of another language by hand: \"line\" and \"vars\")", filepath.Base(cmd.File))
	}
	if _, err := os.Stat(cmd.File); err != nil {
		return rep.fail(exitInput, kindInput, "%v", err)
	}
	bin, err := exec.LookPath(cmd.Python)
	if err != nil {
		rep.helpf("taker trace FILE --call '...' --python /path/to/python3")
		return rep.fail(exitFail, kindOutput, "%s is not on PATH", cmd.Python)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cmd.Timeout)*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	c := exec.CommandContext(ctx, bin, "-c", pyTracer, cmd.File, cmd.Call, fmt.Sprint(cmd.Max))
	c.Stdout, c.Stderr = &stdout, &stderr
	err = c.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return rep.fail(exitFail, kindOutput, "the call did not finish in %d s and was killed; raise --timeout or trace a smaller input", cmd.Timeout)
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
			msg = msg[i+1:]
		}
		return rep.fail(exitFail, kindOutput, "the call failed: %s", msg)
	}
	var run traceRun
	if err := json.Unmarshal(stdout.Bytes(), &run); err != nil {
		return rep.fail(exitFail, kindOutput, "the tracer's output could not be read: %v", err)
	}
	if len(run.Stops) == 0 {
		return rep.fail(exitFail, kindOutput, "the call ran no line of %s; --call must run code that this file defines", filepath.Base(cmd.File))
	}
	if run.Cut {
		rep.warn("the trace stops at --max %d stops; the call ran more lines", cmd.Max)
	}
	doc := map[string]any{"step": traceStep(cmd.File, &run), "result": run.Result, "stops": len(run.Stops)}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return rep.fail(exitFail, kindOutput, "%v", err)
	}
	data = append(data, '\n')
	if cmd.Output == "-" {
		os.Stdout.Write(data)
	} else if err := os.WriteFile(cmd.Output, data, 0o644); err != nil {
		return rep.fail(exitFail, kindOutput, "%v", err)
	} else {
		rep.infof("wrote %s: %d stops; give each beat its \"text\" and paste \"step\" into a flow's steps", cmd.Output, len(run.Stops))
	}
	return exitOK
}
