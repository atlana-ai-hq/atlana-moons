package opsmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/ops"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
)

func builtin(t *testing.T) []ops.Definition {
	t.Helper()
	list, err := ops.Builtin(ops.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	d := &ops.Dispatcher{}
	if err := d.Register(list...); err != nil {
		t.Fatal(err)
	}
	return d.Definitions()
}

// Only operations that just read are offered: not script.run, not the Go
// pack, and not one whose definition changed since the schema was made.
func TestOnlyReadOnlyOperations(t *testing.T) {
	defs := builtin(t)
	got := Tools(defs).Names()
	want := []string{"context-manifest", "git-diff", "git-summary", "plan-context", "project-inventory", "project-validate", "report-bundle", "run-read"}
	if !slices.Equal(got, want) {
		t.Fatalf("offered %v, want %v", got, want)
	}
	for _, d := range defs {
		if d.ID == "script.run" && Exposed(d) {
			t.Error("script.run is offered")
		}
	}
	// A definition newer than its generated schema isn't offered.
	for i := range defs {
		if defs[i].ID == "git.summary" {
			defs[i].Version++
		}
	}
	if slices.Contains(Tools(defs).Names(), "git-summary") {
		t.Error("a tool whose schema is older than its definition is offered")
	}
	// Every generated tool is about a registered operation, at its version.
	for _, tl := range generated {
		i := slices.IndexFunc(builtin(t), func(d ops.Definition) bool { return d.ID == tl.op })
		if i < 0 || builtin(t)[i].Version != tl.version {
			t.Errorf("generated tool %s doesn't match the registry", tl.name)
		}
	}
}

// fakeSummary stands for git.summary in a test dispatcher. Its input
// "write" makes the run need write: a call through the tools must be
// refused, since they only ever allow read.
type summaryIn struct {
	Task string `json:"task,omitempty"`
}

func dispatcher(t *testing.T) (*ops.Dispatcher, *int) {
	t.Helper()
	ran := 0
	op, err := ops.New(ops.Definition{ID: "git.summary", Version: 1, Summary: "s", Needs: []ops.Capability{ops.Read},
		Limits: ops.Limits{TimeoutMS: 5000, MaxOutputBytes: 1 << 10}},
		func(_ context.Context, in summaryIn) (ops.Job, *ops.Outcome) {
			job := ops.Job{Run: func(context.Context) ops.Outcome { ran++; return ops.Outcome{Status: ops.Success, Output: "fine"} }}
			if in.Task == "write" {
				job.Needs = []ops.Capability{ops.Write}
			}
			return job, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	d := &ops.Dispatcher{}
	if err := d.Register(op); err != nil {
		t.Fatal(err)
	}
	return d, &ran
}

func TestHandleGoesThroughTheDispatcher(t *testing.T) {
	d, ran := dispatcher(t)
	h := Handle(d, Tools(builtin(t)))
	call := func(tool, input string) (orchmcp.Result, ops.Result) {
		res := h(context.Background(), orchmcp.Request{Tool: tool, Input: json.RawMessage(input)})
		var r ops.Result
		_ = json.Unmarshal([]byte(res.Text), &r)
		return res, r
	}
	if res, r := call("git-summary", `{}`); res.IsError || r.Status != ops.Success || *ran != 1 {
		t.Fatalf("%+v", res)
	}
	// An input that needs more than read is refused by the dispatcher.
	if res, r := call("git-summary", `{"task":"write"}`); !res.IsError || r.Status != ops.Denied || r.Error == nil || r.Error.Code != "capability_denied" || *ran != 1 {
		t.Errorf("an input needing write: %+v", res)
	}
	// A bad input is refused, nothing runs.
	if res, _ := call("git-summary", `{"nope":1}`); !res.IsError || *ran != 1 {
		t.Errorf("an unknown field: %+v", res)
	}
	// A tool that isn't offered never reaches the dispatcher.
	for _, name := range []string{"script-run", "go-test", "git.summary", "../git-summary", ""} {
		if res, _ := call(name, `{}`); !res.IsError || !strings.Contains(res.Text, "unknown_tool") {
			t.Errorf("%q: %+v", name, res)
		}
	}
	if *ran != 1 {
		t.Errorf("ran %d times", *ran)
	}
}

// The MCP server lists the offered tools with their schemas and passes a
// call on; a name it doesn't offer gets an error without a call.
func TestServerLists(t *testing.T) {
	s := Tools(builtin(t))
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"script-run","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"run-read","arguments":{"run":"r_1"}}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	var calls []orchmcp.Request
	known := func(n string) bool { _, ok := s.Op(n); return ok }
	if err := orchmcp.ServeTools(strings.NewReader(in), &out, "moons-ops", s.List(), known, func(r orchmcp.Request) orchmcp.Result {
		calls = append(calls, r)
		return orchmcp.Result{Text: "{}"}
	}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	var list struct {
		Result struct {
			Tools []struct {
				Name        string          `json:"name"`
				InputSchema json.RawMessage `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &list); err != nil || len(list.Result.Tools) != len(s.Names()) {
		t.Fatalf("%v %s", err, lines[0])
	}
	var schema map[string]any
	if err := json.Unmarshal(list.Result.Tools[0].InputSchema, &schema); err != nil || schema["additionalProperties"] != false {
		t.Errorf("schema %s", list.Result.Tools[0].InputSchema)
	}
	if !strings.Contains(lines[1], "unknown_tool") || len(calls) != 1 || calls[0].Tool != "run-read" {
		t.Errorf("%s %+v", lines[1], calls)
	}
}
