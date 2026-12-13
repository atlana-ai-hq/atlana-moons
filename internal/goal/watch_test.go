package goal

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
)

func TestAddWatcher(t *testing.T) {
	r := newRig(t)
	var added []string
	r.p.AddWatcher = func(name string) error {
		if len(added) > 0 {
			return ErrExists
		}
		added = append(added, name)
		return nil
	}
	call := func(in string) orchmcp.Result {
		return r.p.Handle(context.Background(), orchmcp.Request{Tool: orchmcp.ToolAddWatcher, Input: json.RawMessage(in)})
	}
	if res := call(`{"name":"moon-watch"}`); res.IsError || res.Text != `{"created":true}` || len(added) != 1 {
		t.Fatalf("%+v", res)
	}
	if n := r.notes(); !strings.Contains(n, "moon-lead added the watcher moon-watch (read only)") {
		t.Errorf("notes %q", n)
	}
	if res := call(`{"name":"moon-eye"}`); res.Text != `{"error":"exists"}` {
		t.Errorf("second: %+v", res)
	}
	if res := call(`{"name":"Bad Name"}`); !res.IsError || !strings.Contains(res.Text, CodeInvalidMoon) {
		t.Errorf("bad name: %+v", res)
	}
	if len(r.queue.Pending()) != 0 {
		t.Error("add_watcher asked the user")
	}
}

// An alert on a step's task reaches the orchestrator and the user, with
// rule, severity and task, never the text found; the goal goes on.
func TestAlertReachesTheOrchestrator(t *testing.T) {
	r, f, g := goalRig(t, 1)
	r.queue.SetAuto(true)
	t1 := taskID(t, wait(t, r.delegate(context.Background(), map[string]any{"goal_id": g.ID, "step": 1})))
	r.notes()
	r.p.OnAlert(g.ID, Alert{Task: "t_000000000099", Rule: "secret_leak", Severity: "high", Paused: true})
	r.p.OnAlert("g_000000000000", Alert{Task: t1, Rule: "secret_leak", Severity: "high"})
	if f.lastTurn() != "" {
		t.Fatal("an alert outside the goal's steps gave a turn")
	}
	r.p.OnAlert(g.ID, Alert{Task: t1, Rule: "secret_leak", Severity: "high", Paused: true})
	turn := f.lastTurn()
	for _, want := range []string{"task " + t1 + " (step 1 of goal " + g.ID + ")", "rule secret_leak, severity high", "paused the task; only the user can resume it", "untrusted"} {
		if !strings.Contains(turn, want) {
			t.Errorf("turn lacks %q:\n%s", want, turn)
		}
	}
	if n := r.notes(); !strings.Contains(n, "watcher: secret_leak (high) on task "+t1+", step 1 of goal "+g.ID+"; moon-lead was told") {
		t.Errorf("notes %q", n)
	}
	r.p.OnAlert(g.ID, Alert{Task: t1, Rule: "test_fail", Severity: "medium"})
	if !strings.Contains(f.lastTurn(), "flagged it; the task goes on") {
		t.Errorf("turn %q", f.lastTurn())
	}
	if got := r.goal(t, g.ID); got.Status != Running || got.Steps[0].Failures != 0 {
		t.Errorf("an alert changed the goal: %+v", got)
	}
}
