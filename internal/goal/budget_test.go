package goal

import (
	"context"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
)

func TestParseTokens(t *testing.T) {
	for in, want := range map[string]int{"200000": 200000, "200k": 200000, "200K": 200000, "1.5M": 1500000, "1m": 1000000, " 2k ": 2000} {
		if got, err := ParseTokens(in); err != nil || got != want {
			t.Errorf("%q: %d %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "0", "-5k", "lots", "999", "1.5", "k", "2kk"} {
		if _, err := ParseTokens(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for n, want := range map[int]string{900: "900", 200000: "200k", 1500: "1.5k", 1500000: "1.5M", 2000000: "2M", 1250000: "1.25M"} {
		if got := FormatTokens(n); got != want {
			t.Errorf("%d: %q", n, got)
		}
	}
}

// US-49: a goal stops when its tasks' tokens reach its budget; a task
// that runs isn't touched, no new step starts, and /resume needs more.
func TestGoalStopsAtItsBudget(t *testing.T) {
	r, f, g := goalRig(t, 2)
	g.Budget = 10000
	if err := r.p.Store.Save(g); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r.p.Queue.SetAuto(true)
	t1 := taskID(t, wait(t, r.delegate(ctx, map[string]any{"goal_id": g.ID, "step": 1})))

	r.p.OnTask(g.ID, TaskEvent{Task: t1, Status: "working", Tokens: 4000})
	// A lower count (a run that was restored) doesn't lower what was spent.
	r.p.OnTask(g.ID, TaskEvent{Task: t1, Status: "working", Tokens: 100})
	// A task that isn't the goal's counts for nothing.
	r.p.OnTask(g.ID, TaskEvent{Task: "t_other", Status: "working", Tokens: 50000})
	if got := r.goal(t, g.ID); got.Used() != 4000 || got.Status != Running {
		t.Fatalf("under budget %+v", got)
	}
	r.p.OnTask(g.ID, TaskEvent{Task: t1, Status: "reported", Report: "done", Tokens: 12000})
	got := r.goal(t, g.ID)
	if got.Status != Stopped || got.StopReason != StopBudget || got.Used() != 12000 || got.Steps[0].Status != Delegated {
		t.Fatalf("at budget %+v", got)
	}
	if n := r.notes(); !strings.Contains(n, "goal "+g.ID+" is stopped: its tasks used 12k of its 10k token budget") {
		t.Errorf("notes %q", n)
	}
	if turn := f.lastTurn(); !strings.Contains(turn, "used 12k of its 10k token budget") || !strings.Contains(turn, "Don't delegate") {
		t.Errorf("turn %q", turn)
	}
	// The running task's approval still finishes its step.
	r.p.OnTask(g.ID, TaskEvent{Task: t1, Status: "approved", Report: "done", Tokens: 12000})
	if got := r.goal(t, g.ID); got.Steps[0].Status != StepDone || got.Status != Stopped {
		t.Fatalf("approved over budget %+v", got)
	}
	if !strings.Contains(f.lastTurn(), "still stopped") {
		t.Errorf("turn %q", f.lastTurn())
	}
	if res := wait(t, r.delegate(ctx, map[string]any{"goal_id": g.ID, "step": 2})); !res.IsError || !strings.Contains(res.Text, CodeGoalStopped) {
		t.Errorf("delegate over budget: %+v", res)
	}
	// Resume needs a budget above what was used.
	if err := r.p.Resume(g.ID, 0); err == nil || !strings.Contains(err.Error(), "--budget") {
		t.Errorf("resume with no budget: %v", err)
	}
	if err := r.p.Resume(g.ID, 12000); err == nil {
		t.Error("resumed at the budget it used")
	}
	if err := r.p.Resume(g.ID, 40000); err != nil {
		t.Fatal(err)
	}
	if got := r.goal(t, g.ID); got.Status != Running || got.Budget != 40000 || got.StopReason != "" {
		t.Fatalf("resumed %+v", got)
	}
	t2 := taskID(t, wait(t, r.delegate(ctx, map[string]any{"goal_id": g.ID, "step": 2})))
	if t2 == "" {
		t.Fatal("no task after resume")
	}
}

// nextStep refuses a goal over its budget even before it is stopped.
func TestNextStepOverBudget(t *testing.T) {
	g := Goal{ID: "g_1", Status: Running, Budget: 1000, Spent: map[string]int{"t_1": 1000}, Steps: []Step{{N: 1, Title: "a", Template: "moon-dev", Prompt: "x", Status: Planned}}}
	if _, _, err := nextStep(g, 1, "", "", ""); err == nil || !strings.Contains(err.Error(), CodeBudgetReached) {
		t.Errorf("%v", err)
	}
}

// The approved goal takes /goal --budget, else tasks.goal_budget.
func TestPlanTakesTheBudget(t *testing.T) {
	r := newRig(t)
	r.p.DefaultBudget = 50000
	for _, c := range []struct{ set, want int }{{200000, 200000}, {0, 50000}} {
		r.p.SetBudget(c.set)
		id := NewID()
		if err := r.p.save(Plan{Goal: id, Answer: approve.Yes}); err != nil {
			t.Fatal(err)
		}
		if got := r.goal(t, id); got.Budget != c.want {
			t.Errorf("set %d: budget %d", c.set, got.Budget)
		}
	}
}

// Ecosystem US-2: the budget is soft. Tasks already running when it is
// reached keep spending until their turns end; every token still counts and
// shows, and nothing new starts.
func TestBudgetOverrunIsCounted(t *testing.T) {
	r, _, g := goalRig(t, 3)
	g.Budget = 10000
	if err := r.p.Store.Save(g); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r.p.Queue.SetAuto(true)
	t1 := taskID(t, wait(t, r.delegate(ctx, map[string]any{"goal_id": g.ID, "step": 1})))
	t2 := taskID(t, wait(t, r.delegate(ctx, map[string]any{"goal_id": g.ID, "step": 2})))
	r.p.OnTask(g.ID, TaskEvent{Task: t1, Status: "working", Tokens: 6000})
	r.p.OnTask(g.ID, TaskEvent{Task: t2, Status: "working", Tokens: 7000})
	if got := r.goal(t, g.ID); got.Status != Stopped || got.Used() != 13000 {
		t.Fatalf("at budget %+v", got)
	}
	// Both turns go on after the stop.
	r.p.OnTask(g.ID, TaskEvent{Task: t1, Status: "reported", Report: "done", Tokens: 9000})
	r.p.OnTask(g.ID, TaskEvent{Task: t2, Status: "reported", Report: "done", Tokens: 8000})
	got := r.goal(t, g.ID)
	if got.Used() != 17000 || got.Status != Stopped || got.Spent[t1] != 9000 || got.Spent[t2] != 8000 {
		t.Fatalf("over budget %+v", got)
	}
	if res := wait(t, r.delegate(ctx, map[string]any{"goal_id": g.ID, "step": 3})); !res.IsError || !strings.Contains(res.Text, CodeGoalStopped) {
		t.Errorf("delegated over budget: %+v", res)
	}
}
