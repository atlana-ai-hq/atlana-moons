package workflow

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// rig is an engine over fakes: operations answer from script, tasks live
// in a map that plays task.json, and the approval queue is the real one.
type rig struct {
	t     *testing.T
	state string
	q     *approve.Queue
	e     *Engine

	mu       sync.Mutex
	opCalls  map[string]int
	script   func(op string, n int) OpResult
	readOnly map[string]bool
	current  func() OpResult
	tasks    map[string]TaskState
	started  []string
	capFull  bool
	cancels  []string
	notes    []string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, state: t.TempDir(), opCalls: map[string]int{}, tasks: map[string]TaskState{},
		readOnly: map[string]bool{"git.summary": true, "git.diff": true, "go.test": false, "script.run": false},
		script:   func(string, int) OpResult { return OpResult{Status: "success"} },
		current:  func() OpResult { return OpResult{Status: "success"} }}
	r.q = approve.New(r.state, nil)
	r.e = New(r.deps())
	t.Cleanup(r.e.Close)
	return r
}

func (r *rig) deps() Deps {
	return Deps{
		Store: Store{Dir: r.state},
		Queue: r.q,
		RunOp: func(ctx context.Context, s moonspec.WorkflowStep) OpResult {
			r.mu.Lock()
			r.opCalls[s.ID]++
			n := r.opCalls[s.ID]
			f := r.script
			r.mu.Unlock()
			res := f(s.ID, n)
			if res.Status == "block" { // waits until cancelled
				<-ctx.Done()
				return OpResult{Status: "cancelled"}
			}
			if res.RunID == "" {
				res.RunID = fmt.Sprintf("op_%s%d", s.ID, n)
			}
			return res
		},
		ReadOnly: func(op string) (bool, bool) {
			ro, ok := r.readOnly[op]
			return ok, ro
		},
		Current: func(context.Context, []string) OpResult {
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.current()
		},
		StartTask: func(_ context.Context, _ string, s moonspec.WorkflowStep) (string, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.capFull {
				return "", errors.New("too_many_tasks: 2 tasks are working")
			}
			id := fmt.Sprintf("t_%012d", len(r.started)+1)
			r.started = append(r.started, id)
			r.tasks[id] = TaskState{Status: "working"}
			return id, nil
		},
		Task: func(id string) (TaskState, bool) {
			r.mu.Lock()
			defer r.mu.Unlock()
			s, ok := r.tasks[id]
			return s, ok
		},
		CancelTask: func(_ context.Context, id string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.cancels = append(r.cancels, id)
			r.tasks[id] = TaskState{Status: "cancelled"}
			return nil
		},
		Moon: func(name string) bool { return name == "moon-dev" },
		Tell: func(_, _, text string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.notes = append(r.notes, text)
		},
	}
}

// task sets task id's record, then sends its update.
func (r *rig) task(id, status, why string) {
	r.mu.Lock()
	r.tasks[id] = TaskState{Status: status, Err: why}
	r.mu.Unlock()
	r.e.OnTask(context.Background(), id, id+":"+status+":"+fmt.Sprint(time.Now().UnixNano()))
}

func (r *rig) wait(id string, ok func(Run) bool) Run {
	r.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		run, _ := r.e.Get(id)
		if ok(run) {
			return run
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("run %s: %+v", id, run)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func status(s Status) func(Run) bool { return func(r Run) bool { return r.Status == s } }

func steps(r Run) string {
	var b []string
	for _, s := range r.Steps {
		b = append(b, s.ID+"="+string(s.Status))
	}
	return strings.Join(b, " ")
}

func flow(par int, s ...moonspec.WorkflowStep) *moonspec.Workflow {
	return &moonspec.Workflow{APIVersion: "moons/v1", Kind: "workflow", Name: "ship", MaxParallel: par, Steps: s}
}

func op(id, name string, needs ...string) moonspec.WorkflowStep {
	return moonspec.WorkflowStep{ID: id, Op: name, Needs: needs}
}

func taskStep(id string, needs ...string) moonspec.WorkflowStep {
	return moonspec.WorkflowStep{ID: id, Task: "moon-dev", Prompt: "do " + id, Needs: needs}
}

func gate(id string, require []string, needs ...string) moonspec.WorkflowStep {
	return moonspec.WorkflowStep{ID: id, Gate: "ship " + id + "?", Require: require, Needs: needs}
}

// Operations that only need each other finish without a provider, two at
// a time, in order of their needs.
func TestOperationsRunAlone(t *testing.T) {
	r := newRig(t)
	run, err := r.e.Start(context.Background(), flow(2, op("a", "git.summary"), op("b", "git.diff", "a"), op("c", "go.test", "a")), "moon-a")
	if err != nil {
		t.Fatal(err)
	}
	got := r.wait(run.ID, status(Done))
	if steps(got) != "a=done b=done c=done" || got.Steps[1].OpRun != "op_b1" {
		t.Errorf("%s %+v", steps(got), got.Steps)
	}
	if len(r.started) != 0 {
		t.Errorf("tasks %v", r.started)
	}
	if saved, _ := r.e.d.Store.Get(run.ID); saved.Status != Done || saved.Seq < 4 {
		t.Errorf("saved %+v", saved)
	}
}

// The engine never reaches a model: it imports no provider driver, no moon,
// and not the task or ops packages it is given functions of.
func TestNoModel(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skip(err)
	}
	for _, p := range strings.Fields(string(out)) {
		if strings.Contains(p, "/internal/provider/") || strings.HasSuffix(p, "/internal/moon") || strings.HasSuffix(p, "/internal/task") || strings.HasSuffix(p, "/internal/ops") {
			t.Errorf("imports %s", p)
		}
	}
}

func TestFailureBlocksWhatNeedsIt(t *testing.T) {
	r := newRig(t)
	r.script = func(id string, _ int) OpResult {
		if id == "a" {
			return OpResult{Status: "failed", Code: "checks_failed", Message: "2 tests failed"}
		}
		return OpResult{Status: "success"}
	}
	run, _ := r.e.Start(context.Background(), flow(1, op("a", "go.test"), op("b", "git.diff", "a"), gate("c", nil, "b")), "moon-a")
	got := r.wait(run.ID, status(Failed))
	if steps(got) != "a=failed b=blocked c=blocked" || r.opCalls["b"] != 0 || len(r.q.Pending()) != 0 {
		t.Errorf("%s calls %v", steps(got), r.opCalls)
	}
}

// A task step is done only when its merge is approved; a report or a pause
// waits, and a duplicate or late event changes nothing.
func TestTaskStepIsDoneWhenMerged(t *testing.T) {
	r := newRig(t)
	run, _ := r.e.Start(context.Background(), flow(1, taskStep("fix"), op("check", "git.summary", "fix")), "moon-a")
	id := r.started[0]
	r.task(id, "reported", "")
	if got := r.wait(run.ID, status(Waiting)); got.Steps[0].Status != StepWaiting || r.opCalls["check"] != 0 {
		t.Fatalf("%s", steps(got))
	}
	r.task(id, "paused", "")
	if got, _ := r.e.Get(run.ID); got.Status == Done || got.Steps[0].Status == StepDone {
		t.Fatalf("paused counts as done: %s", steps(got))
	}
	r.task(id, "approved", "")
	r.wait(run.ID, status(Done))
	// A late "working" event: task.json says approved, so nothing moves.
	r.e.OnTask(context.Background(), id, id+":working:old")
	key := id + ":approved:dup"
	r.e.OnTask(context.Background(), id, key)
	r.e.OnTask(context.Background(), id, key)
	if got, _ := r.e.Get(run.ID); got.Status != Done || r.opCalls["check"] != 1 || len(r.started) != 1 {
		t.Errorf("%s calls %v started %v", steps(got), r.opCalls, r.started)
	}
}

// Out of order: the approval event arrives before the report's.
func TestEventsOutOfOrder(t *testing.T) {
	r := newRig(t)
	run, _ := r.e.Start(context.Background(), flow(1, taskStep("fix")), "moon-a")
	id := r.started[0]
	r.mu.Lock()
	r.tasks[id] = TaskState{Status: "approved"}
	r.mu.Unlock()
	r.e.OnTask(context.Background(), id, id+":reported:1") // stale event, current record
	if got := r.wait(run.ID, status(Done)); got.Steps[0].Status != StepDone {
		t.Errorf("%s", steps(got))
	}
}

// A gate waits for a person, even in auto mode, with a stable request id;
// a yes goes on and a no fails what needs it.
func TestGateIsForAPerson(t *testing.T) {
	r := newRig(t)
	r.q.SetAuto(true)
	run, _ := r.e.Start(context.Background(), flow(1, op("a", "git.summary"), gate("ok", []string{"a"}, "a"), op("b", "git.diff", "ok")), "moon-a")
	got := r.wait(run.ID, status(Waiting))
	p := r.q.Pending()
	if len(p) != 1 || p[0].Kind != approve.KindWorkflowGate || p[0].ID != gateID(run.ID, "ok", 0, 0) || p[0].Run != run.ID || got.Steps[1].Approval != p[0].ID {
		t.Fatalf("pending %+v step %+v", p, got.Steps[1])
	}
	time.Sleep(50 * time.Millisecond)
	if got, _ := r.e.Get(run.ID); got.Steps[1].Status != StepWaiting || r.opCalls["b"] != 0 {
		t.Fatalf("answered without a person: %s", steps(got))
	}
	if n := strings.Count(strings.Join(r.notes, "\n"), p[0].ID); n != 1 {
		t.Errorf("asked %d times: %v", n, r.notes)
	}
	if err := r.e.Answer(context.Background(), run.ID, "b", true, ""); err == nil {
		t.Error("answered an op step")
	}
	if err := r.e.Answer(context.Background(), run.ID, "ok", true, "looks right"); err != nil {
		t.Fatal(err)
	}
	r.wait(run.ID, status(Done))
	log, _ := approve.Log(r.state)
	if len(log) != 1 || log[0].By != approve.ByUser || log[0].Answer != approve.Yes || log[0].Kind != approve.KindWorkflowGate {
		t.Errorf("log %+v", log)
	}
	if err := r.e.Answer(context.Background(), run.ID, "ok", true, ""); err == nil {
		t.Error("answered twice")
	}

	r2 := newRig(t)
	run2, _ := r2.e.Start(context.Background(), flow(1, gate("ok", nil), op("b", "git.diff", "ok")), "moon-a")
	r2.wait(run2.ID, status(Waiting))
	if err := r2.e.Answer(context.Background(), run2.ID, "ok", false, "not yet"); err != nil {
		t.Fatal(err)
	}
	if got := r2.wait(run2.ID, status(Failed)); steps(got) != "ok=failed b=blocked" || got.Steps[0].Code != CodeRejected {
		t.Errorf("%s", steps(got))
	}
}

// Before a gate is asked, the operations it requires must still be about
// the files as they are: ones that only read run once more, others block.
func TestGateNeedsCurrentEvidence(t *testing.T) {
	r := newRig(t)
	stale := true
	r.current = func() OpResult {
		if stale {
			stale = false
			return OpResult{Status: "unknown", Code: "stale_snapshot"}
		}
		return OpResult{Status: "success"}
	}
	run, _ := r.e.Start(context.Background(), flow(1, op("a", "git.diff"), gate("ok", []string{"a"}, "a")), "moon-a")
	got := r.wait(run.ID, status(Waiting))
	if r.opCalls["a"] != 2 || got.Steps[1].Approval != gateID(run.ID, "ok", 1, 0) {
		t.Errorf("calls %v step %+v", r.opCalls, got.Steps[1])
	}

	// Still stale after the rerun: one rerun only, then the gate blocks.
	r3 := newRig(t)
	r3.current = func() OpResult { return OpResult{Status: "unknown", Code: "stale_snapshot"} }
	run3, _ := r3.e.Start(context.Background(), flow(1, op("a", "git.diff"), gate("ok", []string{"a"}, "a")), "moon-a")
	if got := r3.wait(run3.ID, status(Failed)); got.Steps[1].Code != CodeStale || r3.opCalls["a"] != 2 {
		t.Errorf("%s calls %v", steps(got), r3.opCalls)
	}

	r2 := newRig(t)
	r2.current = func() OpResult { return OpResult{Status: "unknown", Code: "stale_snapshot", Message: "files changed"} }
	run2, _ := r2.e.Start(context.Background(), flow(1, op("t", "go.test"), gate("ok", []string{"t"}, "t")), "moon-a")
	got2 := r2.wait(run2.ID, status(Failed))
	if got2.Steps[1].Status != StepBlocked || got2.Steps[1].Code != CodeStale || r2.opCalls["t"] != 1 || len(r2.q.Pending()) != 0 {
		t.Errorf("%s %+v calls %v", steps(got2), got2.Steps[1], r2.opCalls)
	}
}

// Retries are bounded, and only for what says nothing about the work.
func TestRetriesAreBounded(t *testing.T) {
	r := newRig(t)
	r.script = func(string, int) OpResult { return OpResult{Status: "timed_out", Code: "timed_out"} }
	s := op("a", "git.summary")
	s.Retries = 2
	w := op("w", "go.test")
	w.Retries = 2
	run, _ := r.e.Start(context.Background(), flow(2, s, w), "moon-a")
	r.wait(run.ID, status(Failed))
	if r.opCalls["a"] != 3 || r.opCalls["w"] != 1 {
		t.Errorf("calls %v: a read-only op tries 3 times, one that writes once", r.opCalls)
	}

	r2 := newRig(t)
	ts := taskStep("fix")
	ts.Retries = 1
	run2, _ := r2.e.Start(context.Background(), flow(1, ts), "moon-a")
	r2.task(r2.started[0], "failed", "rate_limited: try later")
	r2.wait(run2.ID, func(x Run) bool { return len(r2.started) == 2 })
	r2.task(r2.started[1], "failed", "rate_limited: try later")
	if got := r2.wait(run2.ID, status(Failed)); len(r2.started) != 2 || got.Steps[0].Attempts != 2 {
		t.Errorf("started %v %+v", r2.started, got.Steps[0])
	}
	r3 := newRig(t)
	ts.Retries = 3
	run3, _ := r3.e.Start(context.Background(), flow(1, ts), "moon-a")
	r3.task(r3.started[0], "failed", "the tests don't pass")
	if r3.wait(run3.ID, status(Failed)); len(r3.started) != 1 {
		t.Errorf("a real failure was retried: %v", r3.started)
	}
}

// Past tasks.max_running a task step waits; another task ending frees room.
func TestTaskWaitsForRoom(t *testing.T) {
	r := newRig(t)
	r.capFull = true
	run, _ := r.e.Start(context.Background(), flow(1, taskStep("fix")), "moon-a")
	if got, _ := r.e.Get(run.ID); got.Status != Running || got.Steps[0].Status != StepPending || got.Steps[0].Attempts != 0 {
		t.Fatalf("%+v", got)
	}
	r.mu.Lock()
	r.capFull = false
	r.mu.Unlock()
	r.e.OnTask(context.Background(), "t_other", "t_other:approved:1")
	if got := r.wait(run.ID, func(x Run) bool { return x.Steps[0].Status == StepRunning }); got.Steps[0].TaskID == "" {
		t.Errorf("%+v", got.Steps[0])
	}
}

func TestCancel(t *testing.T) {
	r := newRig(t)
	r.script = func(id string, _ int) OpResult { return OpResult{Status: "block"} }
	run, _ := r.e.Start(context.Background(), flow(3, taskStep("fix"), op("slow", "go.test"), gate("ok", nil)), "moon-a")
	r.wait(run.ID, status(Running))
	if err := r.e.Cancel(context.Background(), run.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := r.e.Get(run.ID)
	if got.Status != Cancelled || steps(got) != "fix=cancelled slow=cancelled ok=cancelled" || len(r.cancels) != 1 || len(r.q.Pending()) != 0 {
		t.Errorf("%s cancels %v pending %v", steps(got), r.cancels, r.q.Pending())
	}
	r.e.Close() // the operation saw its cancel and returned
	if got, _ := r.e.d.Store.Get(run.ID); got.Status != Cancelled {
		t.Errorf("saved %s", got.Status)
	}
	if err := r.e.Cancel(context.Background(), run.ID); err == nil {
		t.Error("cancelled twice")
	}
}

// crashed saves a run as a stopped process left it.
func crashed(t *testing.T, r *rig, w *moonspec.Workflow, st ...Step) Run {
	t.Helper()
	run := Run{ID: NewID(), Workflow: w.Name, Digest: w.Digest(), Status: Running, Steps: st, CreatedAt: time.Now()}
	if err := r.e.d.Store.SaveSpec(run.ID, w); err != nil {
		t.Fatal(err)
	}
	if err := r.e.d.Store.Save(run); err != nil {
		t.Fatal(err)
	}
	return run
}

// After a restart: an operation that writes isn't run again, one that only
// reads is, a gate keeps its id, and a task is read from task.json.
func TestRestore(t *testing.T) {
	r := newRig(t)
	w := flow(3, op("read", "git.summary"), op("write", "script.run"), taskStep("fix"), gate("ok", nil), op("after", "git.diff", "write"))
	r.tasks["t_000000000009"] = TaskState{Status: "approved"}
	id := gateID("w_000000000001", "ok", 0, 0)
	_ = id
	run := crashed(t, r, w,
		Step{ID: "read", Status: StepRunning, Attempts: 1},
		Step{ID: "write", Status: StepRunning, Attempts: 1},
		Step{ID: "fix", Status: StepRunning, TaskID: "t_000000000009", Attempts: 1},
		Step{ID: "ok", Status: StepWaiting},
		Step{ID: "after", Status: StepPending})
	// The gate was asked before the stop, with its stable id.
	st := run.Steps[3]
	st.Approval = gateID(run.ID, "ok", 0, 0)
	run.Steps[3] = st
	_ = r.e.d.Store.Save(run)

	if failed := r.e.Restore(context.Background()); len(failed) != 0 {
		t.Fatal(failed)
	}
	got := r.wait(run.ID, func(x Run) bool { return x.Steps[0].Status == StepDone })
	if got.Steps[1].Status != StepUnknown || got.Steps[1].Code != CodeUncertain || r.opCalls["write"] != 0 {
		t.Errorf("write: %+v calls %v", got.Steps[1], r.opCalls)
	}
	if got.Steps[2].Status != StepDone || got.Steps[4].Status != StepBlocked || r.opCalls["after"] != 0 {
		t.Errorf("%s", steps(got))
	}
	if p := r.q.Pending(); len(p) != 1 || p[0].ID != gateID(run.ID, "ok", 0, 0) {
		t.Errorf("gate %+v", p)
	}
	// The gate still waits: the run stops only once it is answered.
	if err := r.e.Answer(context.Background(), run.ID, "ok", true, ""); err != nil {
		t.Fatal(err)
	}
	if got := r.wait(run.ID, status(Stopped)); !strings.Contains(got.Steps[1].Note, "/workflow resume") {
		t.Errorf("%+v", got.Steps[1])
	}
	// A person's resume runs the uncertain step again.
	if err := r.e.Resume(context.Background(), run.ID); err != nil {
		t.Fatal(err)
	}
	r.wait(run.ID, status(Done))
	if r.opCalls["write"] != 1 || r.opCalls["after"] != 1 {
		t.Errorf("calls %v", r.opCalls)
	}
}

// A run's definition is the one it started with; a changed one is refused.
func TestRestoreKeepsItsDefinition(t *testing.T) {
	r := newRig(t)
	w := flow(1, op("a", "git.summary"))
	run := crashed(t, r, w, Step{ID: "a", Status: StepPending})
	w.Steps[0].Op = "git.diff"
	_ = r.e.d.Store.SaveSpec(run.ID, w)
	if failed := r.e.Restore(context.Background()); failed[run.ID] == nil {
		t.Error("a changed definition was restored")
	}
}

func TestStartChecksWhatExists(t *testing.T) {
	r := newRig(t)
	for _, w := range []*moonspec.Workflow{flow(1, op("a", "no.such")), flow(1, moonspec.WorkflowStep{ID: "x", Task: "moon-ghost", Prompt: "p"})} {
		if _, err := r.e.Start(context.Background(), w, ""); err == nil {
			t.Errorf("%+v started", w.Steps[0])
		}
	}
	if len(r.e.d.Store.List()) != 0 {
		t.Error("a refused run was saved")
	}
}

// A gate that asks again, after its run was rejected and resumed, is another
// question: an answer to the first one doesn't reach it, and it is told again.
func TestResumedGateIsANewQuestion(t *testing.T) {
	r, ctx := newRig(t), context.Background()
	run, _ := r.e.Start(ctx, flow(1, gate("ok", nil), op("b", "git.diff", "ok")), "moon-a")
	first := r.wait(run.ID, status(Waiting)).Steps[0].Approval
	if err := r.e.AnswerAsked(ctx, run.ID, "ok", first, false, "not yet"); err != nil {
		t.Fatal(err)
	}
	r.wait(run.ID, status(Failed))
	if err := r.e.Resume(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	second := r.wait(run.ID, status(Waiting)).Steps[0].Approval
	if second == first || !strings.Contains(strings.Join(r.notes, "\n"), second) {
		t.Fatalf("asked as %s, then %s: %v", first, second, r.notes)
	}
	if err := r.e.AnswerAsked(ctx, run.ID, "ok", first, true, ""); err == nil {
		t.Fatal("an answer to the first question answered the second")
	}
	if err := r.e.AnswerAsked(ctx, run.ID, "ok", second, true, ""); err != nil {
		t.Fatal(err)
	}
	r.wait(run.ID, status(Done))
}
