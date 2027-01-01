package goal

import (
	"context"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
)

// togetherRig is a goal of n steps whose first two run at the same time.
func togetherRig(t *testing.T, n int) (r rig, f *runner, g Goal, t1, t2 string) {
	t.Helper()
	r, f, g = goalRig(t, n)
	g.ApproveRest = true
	if err := r.p.Store.Save(g); err != nil {
		t.Fatal(err)
	}
	t1 = taskID(t, wait(t, r.delegate(context.Background(), map[string]any{"goal_id": g.ID, "step": 1})))
	t2 = taskID(t, wait(t, r.delegate(context.Background(), map[string]any{"goal_id": g.ID, "step": 2})))
	if got := r.goal(t, g.ID); got.Steps[0].Status != Delegated || got.Steps[1].Status != Delegated {
		t.Fatalf("goal %+v", got)
	}
	return r, f, g, t1, t2
}

func says(t *testing.T, turn string, want, not []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(turn, w) {
			t.Errorf("turn lacks %q:\n%s", w, turn)
		}
	}
	for _, w := range not {
		if strings.Contains(turn, w) {
			t.Errorf("turn has %q:\n%s", w, turn)
		}
	}
}

// Two steps at once, approved in either order: after the first, the
// orchestrator hears which one still runs and isn't asked for a step that
// doesn't exist; after the second, the goal is done.
func TestTwoStepsAtOnce(t *testing.T) {
	for _, second := range []bool{false, true} {
		r, f, g, t1, t2 := togetherRig(t, 2)
		left := "step 2 (task " + t2 + ")"
		if second {
			t1, t2 = t2, t1
			left = "step 1 (task " + t2 + ")"
		}
		r.p.OnTask(g.ID, TaskEvent{Task: t1, Status: "approved", Report: "one"})
		says(t, f.lastTurn(), []string{"approved and merged", "Still running: " + left + ".", "No planned step is left", "<report>\none"},
			[]string{"Write the next step", "every step of the goal is done"})
		if got := r.goal(t, g.ID); got.Status != Running {
			t.Fatalf("goal %+v", got)
		}
		r.p.OnTask(g.ID, TaskEvent{Task: t2, Status: "approved", Report: "two"})
		says(t, f.lastTurn(), []string{"every step of the goal is done"}, []string{"Still running"})
		if got := r.goal(t, g.ID); got.Status != Done {
			t.Fatalf("goal %+v", got)
		}
	}
}

// A third step waits for both: it is still asked for, with a warning while
// one of them runs.
func TestStepThatWaitsForTwo(t *testing.T) {
	r, f, g, t1, t2 := togetherRig(t, 3)
	r.p.OnTask(g.ID, TaskEvent{Task: t1, Status: "approved"})
	says(t, f.lastTurn(), []string{"call delegate", "Still running: step 2 (task " + t2 + ").", "only what doesn't need their results"}, []string{"No planned step"})
	r.p.OnTask(g.ID, TaskEvent{Task: t2, Status: "approved"})
	says(t, f.lastTurn(), []string{"call delegate"}, []string{"Still running"})
}

// One of two fails: the other goes on, and the failed one can start again.
func TestOneOfTwoFails(t *testing.T) {
	r, f, g, t1, t2 := togetherRig(t, 2)
	r.p.OnTask(g.ID, TaskEvent{Task: t1, Status: "failed", Err: "no network"})
	says(t, f.lastTurn(), []string{"failed: no network", "Delegate it again", "Still running: step 2 (task " + t2 + ")."}, nil)
	r.p.OnTask(g.ID, TaskEvent{Task: t2, Status: "approved"})
	says(t, f.lastTurn(), []string{"call delegate"}, []string{"Still running", "every step of the goal is done"})
	again := taskID(t, wait(t, r.delegate(context.Background(), map[string]any{"goal_id": g.ID, "step": 1})))
	r.p.OnTask(g.ID, TaskEvent{Task: again, Status: "approved"})
	if got := r.goal(t, g.ID); got.Status != Done {
		t.Fatalf("goal %+v", got)
	}
}

// The budget is reached by one of two: no new step starts, and the one that
// runs still counts when it is approved.
func TestBudgetWithTwoAtOnce(t *testing.T) {
	r, f, g, t1, t2 := togetherRig(t, 3)
	g = r.goal(t, g.ID)
	g.Budget = 1000
	if err := r.p.Store.Save(g); err != nil {
		t.Fatal(err)
	}
	r.p.OnTask(g.ID, TaskEvent{Task: t1, Status: "approved", Tokens: 1500})
	if res := wait(t, r.delegate(context.Background(), map[string]any{"goal_id": g.ID, "step": 3})); !res.IsError {
		t.Errorf("step 3 started over the budget: %+v", res)
	}
	r.p.OnTask(g.ID, TaskEvent{Task: t2, Status: "approved", Tokens: 700})
	got := r.goal(t, g.ID)
	if got.Status != Stopped || got.Used() != 2200 || got.Steps[1].Status != StepDone {
		t.Errorf("goal %+v", got)
	}
	says(t, f.lastTurn(), []string{"still stopped"}, []string{"Write the next step"})
}

// tasks.max_running is reached: the second step stays planned and is asked
// for again once the first is over.
func TestNoRoomForTheSecond(t *testing.T) {
	r, f, g := goalRig(t, 2)
	g.ApproveRest = true
	if err := r.p.Store.Save(g); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t1 := taskID(t, wait(t, r.delegate(ctx, map[string]any{"goal_id": g.ID, "step": 1})))
	f.fail = &Error{CodeTooManyTasks, "1 task is working"}
	if res := wait(t, r.delegate(ctx, map[string]any{"goal_id": g.ID, "step": 2})); !res.IsError || !strings.Contains(res.Text, CodeTooManyTasks) {
		t.Fatalf("%+v", res)
	}
	f.fail = nil
	r.p.OnTask(g.ID, TaskEvent{Task: t1, Status: "approved"})
	says(t, f.lastTurn(), []string{"call delegate"}, []string{"Still running"})
	taskID(t, wait(t, r.delegate(ctx, map[string]any{"goal_id": g.ID, "step": 2})))
}

// What the orchestrator is told: independent steps together, dependent ones
// after a merge, and that moons does commit.
func TestBriefOnSteps(t *testing.T) {
	says(t, orchmcp.Brief, []string{"at the same time", "When in doubt, it does", "waits until that one is merged", "don't say that the work stays uncommitted"},
		[]string{"step 1 only", "one step at a time"})
}

// A sub-goal and a task at once: whichever ends first, the turn names the
// other.
func TestSubGoalAndStepAtOnce(t *testing.T) {
	f := newForest(t, "moon-product", "moon-front")
	root := f.goal("moon-product", nil, "moon-dev", "moon-front")
	f.call("moon-product", orchmcp.ToolDelegate, map[string]any{"goal_id": root.ID, "step": 1})
	child := f.subGoal(root, 2)
	f.approveTask(root.ID, 1, 100)
	says(t, f.run["moon-product"].lastTurn(), []string{"Still running: step 2 (sub-goal " + child + ").", "No planned step is left"}, []string{"Write the next step"})
	f.plan("moon-front", child, "moon-dev")
	f.call("moon-front", orchmcp.ToolDelegate, map[string]any{"goal_id": child, "step": 1})
	f.approveTask(child, 1, 50)
	if g := f.get(root.ID); g.Status != Done {
		t.Fatalf("root %+v", g)
	}
}
