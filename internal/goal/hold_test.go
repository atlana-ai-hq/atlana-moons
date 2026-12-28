package goal

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
)

// holdRig is a goal of one step at work, while the orchestrator's turn, still
// running, asks for a second one. free ends that turn; closed are the goals
// that closed late, with their last task.
type holdRig struct {
	rig
	f      *runner
	g      Goal
	t1     string
	out    <-chan orchmcp.Result
	ask    Ask
	cancel context.CancelFunc
	later  []func() (string, bool)
	closed []string
}

func newHoldRig(t *testing.T) *holdRig {
	t.Helper()
	r, f, g := goalRig(t, 1)
	h := &holdRig{rig: r, f: f, g: g}
	r.p.Later = func(fn func() (string, bool)) {
		f.mu.Lock()
		h.later = append(h.later, fn)
		f.mu.Unlock()
	}
	r.p.Closed = func(goal, task string) { h.closed = append(h.closed, goal+" "+task) }
	out := r.delegate(context.Background(), map[string]any{"goal_id": g.ID, "step": 1})
	if err := h.answer(t, r.ask(t), approve.Yes, ""); err != nil {
		t.Fatal(err)
	}
	h.t1 = taskID(t, wait(t, out))
	h.queued(t)
	h.free(t)
	h.more(t)
	return h
}

// more asks for step 2.
func (h *holdRig) more(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h.cancel = cancel
	h.out = h.delegate(ctx, map[string]any{"goal_id": h.g.ID, "step": 2, "template": "moon-dev", "title": "More", "prompt": "more"})
	h.ask = h.rig.ask(t)
}

func (h *holdRig) answer(t *testing.T, a Ask, ans approve.Answer, note string) error {
	t.Helper()
	return h.p.Answer(context.Background(), a.ID, ans, note, nil)
}

func (h *holdRig) approved(task string) {
	h.p.OnTask(h.g.ID, TaskEvent{Task: task, Status: "approved", Report: "report of " + task})
}

// free ends the orchestrator's turn and returns the turn it gets then.
func (h *holdRig) free(t *testing.T) string {
	t.Helper()
	h.f.mu.Lock()
	later := h.later
	h.later = nil
	h.f.mu.Unlock()
	var turns []string
	for _, fn := range later {
		text, ready := fn()
		if !ready {
			t.Fatal("not ready, with no call running")
		}
		if text != "" {
			turns = append(turns, text)
		}
	}
	if len(turns) > 1 {
		t.Errorf("%d turns for one goal: %q", len(turns), turns)
	}
	return strings.Join(turns, "\n")
}

func (h *holdRig) status(t *testing.T, want Status, steps int) {
	t.Helper()
	if g := h.goal(t, h.g.ID); g.Status != want || len(g.Steps) != steps {
		t.Fatalf("goal is %s with %d steps, want %s with %d", g.Status, len(g.Steps), want, steps)
	}
}

// The delivery audit's case: the last step is approved while a new one waits.
func TestGoalWaitsForTheStepAskedFor(t *testing.T) {
	h := newHoldRig(t)
	h.approved(h.t1)
	h.status(t, Running, 1)
	if h.f.lastTurn() != "" || strings.Contains(h.notes(), "is done") {
		t.Fatalf("said something too soon: %q", h.f.lastTurn())
	}
	if err := h.answer(t, h.ask, approve.Yes, ""); err != nil {
		t.Fatal(err)
	}
	t2 := taskID(t, wait(t, h.out))
	h.queued(t)
	turn := h.free(t)
	for _, want := range []string{"step 1 of goal " + h.g.ID, "approved and merged", "call delegate", "<report>\nreport of " + h.t1} {
		if !strings.Contains(turn, want) {
			t.Errorf("turn lacks %q: %s", want, turn)
		}
	}
	h.status(t, Running, 2)
	h.approved(t2)
	h.status(t, Done, 2)
	if len(h.f.started) != 2 || !strings.Contains(h.f.lastTurn(), "every step of the goal is done") {
		t.Errorf("started %v, turn %q", h.f.started, h.f.lastTurn())
	}
}

// Rejecting or withdrawing the request closes the goal once the
// orchestrator's turn is over, and a closed goal stays closed.
func TestGoalClosesWhenTheRequestIsGone(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *holdRig){
		"rejected": func(t *testing.T, h *holdRig) {
			if err := h.answer(t, h.ask, approve.No, "enough"); err != nil {
				t.Fatal(err)
			}
		},
		"withdrawn": func(_ *testing.T, h *holdRig) { h.cancel() },
	} {
		for _, first := range []bool{true, false} {
			h := newHoldRig(t)
			if first {
				h.approved(h.t1)
			}
			end(t, h)
			wait(t, h.out)
			if !first { // the turn still runs: the orchestrator may ask again
				h.approved(h.t1)
			}
			h.status(t, Running, 1)
			h.queued(t) // right after the answer
			turn := h.free(t)
			h.status(t, Done, 1)
			if !strings.Contains(turn, "every step of the goal is done") || !strings.Contains(turn, "report of "+h.t1) {
				t.Errorf("%s: turn %q", name, turn)
			}
			if len(h.closed) != 1 || h.closed[0] != h.g.ID+" "+h.t1 || !strings.Contains(h.notes(), "is done: all 1 steps") {
				t.Errorf("%s: closed %v", name, h.closed)
			}
			if res := wait(t, h.delegate(context.Background(), map[string]any{"goal_id": h.g.ID, "step": 2, "template": "moon-dev", "prompt": "p"})); !strings.Contains(res.Text, CodeGoalDone) {
				t.Errorf("%s: a closed goal took a step: %+v", name, res)
			}
		}
	}
}

// queued waits until the call that ended queued its check.
func (h *holdRig) queued(t *testing.T) {
	t.Helper()
	for range 500 {
		h.f.mu.Lock()
		n := len(h.later)
		h.f.mu.Unlock()
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("nothing queued")
}

// A rejection says what to change, so the same turn can ask again.
func TestRejectedStepCanComeBackChanged(t *testing.T) {
	h := newHoldRig(t)
	h.approved(h.t1)
	if err := h.answer(t, h.ask, approve.No, "smaller"); err != nil {
		t.Fatal(err)
	}
	wait(t, h.out)
	h.more(t)
	h.f.mu.Lock()
	settle := h.later
	h.f.mu.Unlock()
	for _, fn := range settle {
		if _, ready := fn(); ready {
			t.Fatal("settled while a request waits")
		}
	}
	if err := h.answer(t, h.ask, approve.Yes, ""); err != nil {
		t.Fatal(err)
	}
	taskID(t, wait(t, h.out))
	h.status(t, Running, 2)
}

// An approved step that didn't start keeps the goal open: a person wants it.
func TestApprovedStepThatDidntStart(t *testing.T) {
	h := newHoldRig(t)
	h.f.fail = errors.New(CodeTooManyTasks + ": 2 are working")
	if err := h.answer(t, h.ask, approve.Yes, ""); err == nil {
		t.Fatal("started")
	}
	wait(t, h.out)
	h.queued(t)
	if turn := h.free(t); turn != "" {
		t.Errorf("turn %q", turn)
	}
	h.approved(h.t1)
	h.status(t, Running, 1)
	if !strings.Contains(h.f.lastTurn(), "didn't start") {
		t.Errorf("turn %q", h.f.lastTurn())
	}
	h.f.fail = nil
	h.more(t)
	if err := h.answer(t, h.ask, approve.Yes, ""); err != nil {
		t.Fatal(err)
	}
	h.approved(taskID(t, wait(t, h.out)))
	h.queued(t)
	h.free(t)
	h.status(t, Done, 2)
}

// A goal that stopped meanwhile doesn't close over the approved step.
func TestStoppedGoalKeepsTheApprovedStep(t *testing.T) {
	h := newHoldRig(t)
	h.approved(h.t1)
	g := h.goal(t, h.g.ID)
	g.Status, g.StopReason = Stopped, StopBudget
	if err := h.p.Store.Save(g); err != nil {
		t.Fatal(err)
	}
	if err := h.answer(t, h.ask, approve.Yes, ""); err == nil {
		t.Fatal("started a step of a stopped goal")
	}
	wait(t, h.out)
	h.queued(t)
	if turn := h.free(t); !strings.Contains(turn, "still stopped") {
		t.Errorf("turn %q", turn)
	}
	h.status(t, Stopped, 1)
}

// After a restart nothing waits any more: the goal closes without a turn.
// Other orchestrators' goals and goals with work left stay as they are.
func TestRestoreClosesWhatWaited(t *testing.T) {
	r, f, g := goalRig(t, 2)
	left := g
	left.ID = NewID()
	left.Steps = []Step{{N: 1, Status: StepDone, TaskID: "t_1"}}
	other := left
	other.ID, other.Orchestrator = NewID(), "moon-other"
	for _, x := range []Goal{left, other} {
		if err := r.p.Store.Save(x); err != nil {
			t.Fatal(err)
		}
	}
	var closed []string
	r.p.Closed = func(goal, task string) { closed = append(closed, goal+" "+task) }
	for range 2 {
		if err := r.p.Restore(); err != nil {
			t.Fatal(err)
		}
	}
	if r.goal(t, left.ID).Status != Done || r.goal(t, other.ID).Status != Running || r.goal(t, g.ID).Status != Running {
		t.Error("wrong goals closed")
	}
	if len(closed) != 1 || closed[0] != left.ID+" t_1" || f.lastTurn() != "" {
		t.Errorf("closed %v, turn %q", closed, f.lastTurn())
	}
}

// The same holds when the last step is a sub-goal, and its parent hears of a
// sub-goal only once that one closed.
func TestSubGoalWaitsToo(t *testing.T) {
	f := newForest(t, "moon-product", "moon-front")
	root := f.goal("moon-product", nil, "moon-front")
	child := f.subGoal(root, 1)
	f.plan("moon-front", child, "moon-dev")
	f.call("moon-front", orchmcp.ToolDelegate, map[string]any{"goal_id": child, "step": 1})
	var later []func() (string, bool)
	for _, p := range f.planner {
		p.Later = func(fn func() (string, bool)) { later = append(later, fn) }
	}
	for id, p := range map[string]*Planner{child: f.planner["moon-front"], root.ID: f.planner["moon-product"]} {
		p.gmu.Lock()
		p.asking(id)
		p.gmu.Unlock()
	}
	f.approveTask(child, 1, 10)
	if f.get(child).Status != Running || f.get(root.ID).Status != Running {
		t.Fatal("closed while a step waits")
	}
	f.planner["moon-front"].asked(child)
	later[0]()
	if f.get(child).Status != Done || f.get(root.ID).Status != Running || f.get(root.ID).Steps[0].Status != StepDone {
		t.Fatalf("child %+v root %+v", f.get(child), f.get(root.ID))
	}
	f.planner["moon-product"].asked(root.ID)
	if text, _ := later[1](); f.get(root.ID).Status != Done || !strings.Contains(text, "sub-goal "+child) {
		t.Errorf("root %+v, turn %q", f.get(root.ID), text)
	}
}

// The same step asked for twice, and both approved: the second finds it taken
// and doesn't keep the goal open.
func TestStepApprovedTwice(t *testing.T) {
	h := newHoldRig(t)
	first, out := h.ask, h.out
	h.more(t)
	if err := h.answer(t, first, approve.Yes, ""); err != nil {
		t.Fatal(err)
	}
	t2 := taskID(t, wait(t, out))
	if err := h.answer(t, h.ask, approve.Yes, ""); err == nil || !strings.Contains(err.Error(), CodeStepBusy) {
		t.Fatalf("second answer: %v", err)
	}
	wait(t, h.out)
	h.queued(t)
	h.free(t)
	h.approved(h.t1)
	h.approved(t2)
	h.free(t)
	h.status(t, Done, 2)
	if len(h.f.started) != 2 {
		t.Errorf("started %v", h.f.started)
	}
}
