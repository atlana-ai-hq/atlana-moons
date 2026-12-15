package goal

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
)

// forest is several orchestrators' planners on one store, and the Tree
// between them, as the app wires them (US-52). The queue answers every
// approval at once (--auto-approve), so the tools return without waiting.
type forest struct {
	t       *testing.T
	store   Store
	planner map[string]*Planner
	run     map[string]*runner
}

func newForest(t *testing.T, names ...string) *forest {
	dir := t.TempDir()
	q := approve.New(dir, nil)
	q.SetAuto(true)
	f := &forest{t: t, store: Store{Dir: dir}, planner: map[string]*Planner{}, run: map[string]*runner{}}
	tasks := map[string]TaskInfo{}
	for _, n := range names {
		r := &runner{tasks: tasks}
		p := NewPlanner()
		p.Store, p.Queue, p.Moon, p.Tree = f.store, q, n, f
		p.Start, p.Task, p.Notify = r.start, r.task, r.notify
		p.Known = func(string) error { return nil }
		f.planner[n], f.run[n] = p, r
	}
	return f
}

func (f *forest) IsOrchestrator(name string) bool { return f.planner[name] != nil }

func (f *forest) StartGoal(_ context.Context, parent Goal, step Step) (string, error) {
	child := Goal{ID: NewID(), Orchestrator: step.Template, Request: step.Prompt, Status: Proposed, Parent: &Ref{Goal: parent.ID, Step: step.N}}
	if err := f.store.Save(child); err != nil {
		return "", err
	}
	f.planner[step.Template].Given(child, parent.Orchestrator)
	return child.ID, nil
}

func (f *forest) of(id string) *Planner {
	g, err := f.store.Get(id)
	if err != nil {
		return nil
	}
	return f.planner[g.Orchestrator]
}

func (f *forest) ChildOver(child Goal) { f.of(child.Parent.Goal).OnSubGoal(child) }
func (f *forest) Spend(id, task string, tokens int) {
	f.of(id).SpendFrom(id, task, tokens)
}
func (f *forest) Stop(id string)   { f.of(id).StopByParent(id) }
func (f *forest) Resume(id string) { f.of(id).ResumeByParent(id) }

func (f *forest) call(orch, tool string, in any) orchmcp.Result {
	b, _ := json.Marshal(in)
	return f.planner[orch].Handle(context.Background(), orchmcp.Request{Tool: tool, Input: b})
}

func (f *forest) get(id string) Goal {
	g, err := f.store.Get(id)
	if err != nil {
		f.t.Fatal(err)
	}
	return g
}

// goal stores a running goal of orch with steps of these templates.
func (f *forest) goal(orch string, parent *Ref, templates ...string) Goal {
	var st []Step
	for _, tpl := range templates {
		st = append(st, Step{Title: "do " + tpl, Template: tpl, Prompt: "build the " + tpl + " part"})
	}
	st, err := Check(st, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	g := Goal{ID: NewID(), Orchestrator: orch, Request: "build it", Steps: st, Status: Running, Parent: parent}
	if err := f.store.Save(g); err != nil {
		f.t.Fatal(err)
	}
	return g
}

// subGoal delegates step n of g to its orchestrator template and returns
// the sub-goal's id.
func (f *forest) subGoal(g Goal, n int) string {
	f.t.Helper()
	res := f.call(g.Orchestrator, orchmcp.ToolDelegate, map[string]any{"goal_id": g.ID, "step": n})
	var out struct {
		Goal string `json:"goal_id"`
	}
	if res.IsError || json.Unmarshal([]byte(res.Text), &out) != nil || out.Goal == "" {
		f.t.Fatalf("delegate: %+v", res)
	}
	return out.Goal
}

// plan has orch plan sub-goal id with steps of these templates.
func (f *forest) plan(orch, id string, templates ...string) {
	f.t.Helper()
	var st []Step
	for _, tpl := range templates {
		st = append(st, Step{Title: "do " + tpl, Template: tpl, Prompt: "p"})
	}
	if res := f.call(orch, orchmcp.ToolProposePlan, map[string]any{"goal_id": id, "steps": st}); res.IsError || !strings.Contains(res.Text, `"answer":"yes"`) {
		f.t.Fatalf("plan: %+v", res)
	}
}

// approve has the task of step n of goal id approved.
func (f *forest) approveTask(id string, n, tokens int) {
	g := f.get(id)
	f.planner[g.Orchestrator].OnTask(id, TaskEvent{Task: g.Steps[n-1].TaskID, Status: "approved", Report: "did step " + g.Steps[n-1].Title, Tokens: tokens})
}

func TestSubGoalRunsAndReportsBack(t *testing.T) {
	f := newForest(t, "moon-product", "moon-front")
	root := f.goal("moon-product", nil, "moon-dev", "moon-front")
	f.call("moon-product", orchmcp.ToolDelegate, map[string]any{"goal_id": root.ID, "step": 1})
	f.approveTask(root.ID, 1, 100)

	child := f.subGoal(root, 2)
	if turn := f.run["moon-front"].lastTurn(); !strings.Contains(turn, "propose_plan with goal_id "+child) || !strings.Contains(turn, "<request>\nbuild the moon-front part\n</request>") {
		t.Errorf("child's turn %q", turn)
	}
	if g := f.get(root.ID); g.Steps[1].GoalID != child || g.Steps[1].Status != Delegated || len(g.Children) != 1 {
		t.Fatalf("root %+v", g)
	}
	// Without goal_id the plan is a new goal of the user's; with it, the
	// sub-goal's. A plan for a goal that isn't waiting is refused.
	if res := f.call("moon-front", orchmcp.ToolProposePlan, map[string]any{"goal_id": root.ID, "steps": steps(1)}); !res.IsError || !strings.Contains(res.Text, CodeUnknownGoal) {
		t.Errorf("another's goal: %+v", res)
	}
	f.plan("moon-front", child, "moon-dev", "moon-dev")
	if g := f.get(child); g.Status != Running || len(g.Steps) != 2 || g.Parent.Goal != root.ID || g.Request != "build the moon-front part" {
		t.Fatalf("child %+v", g)
	}
	// The parent can follow it with task_status; a third party can't.
	if res := f.call("moon-product", orchmcp.ToolTaskStatus, map[string]any{"goal_id": child}); res.IsError || !strings.Contains(res.Text, `"orchestrator":"moon-front"`) {
		t.Errorf("status %+v", res)
	}

	for n := 1; n <= 2; n++ {
		f.call("moon-front", orchmcp.ToolDelegate, map[string]any{"goal_id": child, "step": n})
		f.approveTask(child, n, 50)
	}
	if g := f.get(child); g.Status != Done {
		t.Fatalf("child %+v", g)
	}
	g := f.get(root.ID)
	if g.Status != Done || g.Steps[1].Status != StepDone {
		t.Fatalf("root %+v", g)
	}
	// Tokens: the child's tasks count in the root too.
	if g.Used() != 200 || f.get(child).Used() != 100 {
		t.Errorf("root used %d, child %d", g.Used(), f.get(child).Used())
	}
	turn := f.run["moon-product"].lastTurn()
	if !strings.Contains(turn, "sub-goal "+child) || !strings.Contains(turn, "Every step of goal "+root.ID+" is done") || !strings.Contains(turn, "untrusted") {
		t.Errorf("parent's turn %q", turn)
	}
}

func TestSubGoalLimits(t *testing.T) {
	f := newForest(t, "moon-a", "moon-b", "moon-c", "moon-d")
	a := f.goal("moon-a", nil, "moon-b", "moon-a")
	// Back to itself: a cycle.
	res := f.call("moon-a", orchmcp.ToolDelegate, map[string]any{"goal_id": a.ID, "step": 2})
	if !res.IsError || !strings.Contains(res.Text, CodeOrchestratorCycle) {
		t.Errorf("self: %+v", res)
	}
	b := f.subGoal(a, 1)
	f.plan("moon-b", b, "moon-a", "moon-c")
	bg := f.get(b)
	if res := f.call("moon-b", orchmcp.ToolDelegate, map[string]any{"goal_id": b, "step": 1}); !res.IsError || !strings.Contains(res.Text, CodeOrchestratorCycle) {
		t.Errorf("A → B → A: %+v", res)
	}
	c := f.subGoal(bg, 2)
	f.plan("moon-c", c, "moon-d")
	if res := f.call("moon-c", orchmcp.ToolDelegate, map[string]any{"goal_id": c, "step": 1}); !res.IsError || !strings.Contains(res.Text, CodeGoalTooDeep) {
		t.Errorf("A → B → C → D: %+v", res)
	}
}

func TestSubGoalStops(t *testing.T) {
	f := newForest(t, "moon-a", "moon-b")
	a := f.goal("moon-a", nil, "moon-b")
	ag := f.get(a.ID)
	ag.Budget = 1000
	if err := f.store.Save(ag); err != nil {
		t.Fatal(err)
	}
	b := f.subGoal(a, 1)
	f.plan("moon-b", b, "moon-dev", "moon-dev")
	f.call("moon-b", orchmcp.ToolDelegate, map[string]any{"goal_id": b, "step": 1})
	bg := f.get(b)

	// The child's task reaches the root's budget: the root stops, and so
	// does the child, because its parent stopped (not as a failure).
	f.planner["moon-b"].OnTask(b, TaskEvent{Task: bg.Steps[0].TaskID, Status: "working", Tokens: 1200})
	if g := f.get(a.ID); g.Status != Stopped || g.StopReason != StopBudget || g.Steps[0].Failures != 0 {
		t.Fatalf("root %+v", g)
	}
	if g := f.get(b); g.Status != Stopped || g.StopReason != StopParent {
		t.Fatalf("child %+v", g)
	}
	// The child can't resume while its parent is stopped; resuming the
	// parent with more budget resumes the child.
	if err := f.planner["moon-b"].Resume(b, 0); err == nil || !strings.Contains(err.Error(), "which is stopped") {
		t.Errorf("resume child: %v", err)
	}
	if err := f.planner["moon-a"].Resume(a.ID, 5000); err != nil {
		t.Fatal(err)
	}
	if g := f.get(b); g.Status != Running {
		t.Fatalf("child after resume %+v", g)
	}

	// The child stops on its own (two failures): the parent's step fails
	// and goes back to it; the child can't resume any more.
	for i := 0; i < 2; i++ {
		f.planner["moon-b"].OnTask(b, TaskEvent{Task: bg.Steps[0].TaskID, Rejected: true, Status: "working"})
	}
	if g := f.get(b); g.Status != Stopped || g.StopReason != "" {
		t.Fatalf("child %+v", g)
	}
	g := f.get(a.ID)
	if g.Status != Running || g.Steps[0].Status != Planned || g.Steps[0].Failures != 1 {
		t.Fatalf("root %+v", g)
	}
	var e *Error
	if err := f.planner["moon-b"].Resume(b, 0); !errors.As(err, &e) || e.Code != CodeHandedBack {
		t.Errorf("resume handed back: %v", err)
	}
	// A third orchestrator can't read the sub-goal.
	if res := f.call("moon-b", orchmcp.ToolTaskStatus, map[string]any{"goal_id": a.ID}); !res.IsError {
		t.Errorf("status of the parent: %+v", res)
	}
}

// Old goal.json files load with no parent.
func TestGoalWithoutParent(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	g := Goal{ID: NewID(), Orchestrator: "moon-lead", Status: Running}
	if err := s.Save(g); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(g.ID)
	if err != nil || got.Parent != nil || got.Children != nil {
		t.Fatalf("%+v %v", got, err)
	}
}
