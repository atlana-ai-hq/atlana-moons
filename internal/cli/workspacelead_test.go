//go:build unix

package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

func (obedient) PassesMCP() bool   { return true }
func (obedient) LimitsTools() bool { return true }

func orchestratorSocket(r provider.Request) string {
	for _, s := range r.MCP {
		if s.Name == orchmcp.Server {
			return s.Args[slices.Index(s.Args, "--socket")+1]
		}
	}
	return ""
}

var goalInTurn = regexp.MustCompile(`\bgoal(?:_id)? (g_[0-9a-f]{12})`)

// lead plays the orchestrator: it plans two steps for dev and hands them out
// one by one.
func lead(socket, turn string) {
	call := func(tool string, in any) string {
		b, _ := json.Marshal(in)
		return orchmcp.Forward(socket, orchmcp.Request{Tool: tool, Input: b}).Text
	}
	m := goalInTurn.FindStringSubmatch(turn)
	if m == nil {
		return
	}
	step := 0
	switch {
	case strings.Contains(turn, "call list_templates, then propose_plan"):
		var plan goal.Plan
		_ = json.Unmarshal([]byte(call(orchmcp.ToolProposePlan, map[string]any{"goal_id": m[1], "steps": []goal.Step{
			{Title: "First", Template: "dev", Prompt: "write a.txt first"}, {Title: "Second", Template: "dev", Prompt: "write b.txt second"}}})), &plan)
		if plan.Answer == approve.Yes {
			step = 1
		}
	case strings.Contains(turn, "step 1 of goal") && strings.Contains(turn, "was approved") && !strings.Contains(turn, "still stopped"):
		step = 2
	case strings.Contains(turn, "1. First (dev): done\n2. Second (dev): planned"):
		step = 2
	}
	if step > 0 {
		call(orchmcp.ToolDelegate, map[string]any{"goal_id": m[1], "step": step})
	}
}

const leadGoal = goalHead + `steps:
  contract: {moon: one/boss, prompt: change the contract}
  client: {moon: two/dev, needs: [{step: contract, tag: v1}], prompt: write a.txt client}
`

func withLead(t *testing.T) (Env, string) {
	t.Helper()
	env, root := twoProjects(t)
	put(t, filepath.Join(root, "one"), map[string]string{".moons/moons/boss/moon.yaml": moonFile("boss", "sonnet") + "role: orchestrator\n"})
	gitIn(t, filepath.Join(root, "one"), "add", ".")
	gitIn(t, filepath.Join(root, "one"), "commit", "-qm", "an orchestrator")
	return env, root
}

func inOne(t *testing.T, env Env, root string, use func(r *session.Remote)) {
	t.Helper()
	a := &App{Env: env}
	a.Env.Cwd = filepath.Join(root, "one")
	c, err := a.dialServer()
	if err != nil {
		t.Fatal(err)
	}
	r, err := session.Dial(c, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	use(r)
}

// answerAsk approves the question of kind that waits in one.
func answerAsk(t *testing.T, env Env, root, kind string) {
	t.Helper()
	var all []tui.GoalAsk
	waitFor(t, "a "+kind, func() bool {
		ok := false
		inOne(t, env, root, func(r *session.Remote) {
			all = r.GoalState().Asks()
			if len(all) == 1 && all[0].Kind == kind {
				ok = r.GoalState().Answer(context.Background(), all[0].ID, string(approve.Yes), "", nil) == nil
			}
		})
		return ok
	}, func() string { b, _ := json.Marshal(all); return string(b) + ws(t, env, "goal") })
}

func goalIn(t *testing.T, env Env, root, id string) goal.Goal {
	t.Helper()
	a := &App{Env: env}
	a.Env.Cwd = filepath.Join(root, "one")
	g, err := a.goalsDir().Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// approveNext approves the nth task of one.
func approveNext(t *testing.T, env Env, root string, n int) string {
	t.Helper()
	waitFor(t, "a task of one", func() bool { return len(tasksIn(env, root, "one")) == n }, func() string { return ws(t, env, "goal") })
	id := ""
	for _, tk := range tasksIn(env, root, "one") {
		if tk.Status != task.Approved {
			id = "one/" + tk.ID
		}
	}
	waitStatus(t, env, id, "reported")
	commit, text := show(t, env, id)
	if commit == "" {
		t.Fatal(text)
	}
	ws(t, env, "tasks", "approve", id, "--commit", commit)
	return id
}

// The orchestrator's plan, its delegations and its merges wait for the person.
// The next step starts only when all its merges are in the tag.
func TestGoalLeadStep(t *testing.T) {
	env, root := withLead(t)
	startWorkspace(t, env, bothRun)
	one := filepath.Join(root, "one")
	id := startGoal(t, env, root, leadGoal)
	waitStep(t, env, id, "contract", stepWorking)
	waitFor(t, "the plan is announced", func() bool { return strings.Contains(ws(t, env, "goal"), "one: questions waiting for your answer: 1") }, func() string { return ws(t, env, "goal") })
	if s := stepOf(t, env, id, "contract"); !strings.Contains(s.Why, "its plan comes first") || len(tasksIn(env, root, "one")) != 0 {
		t.Errorf("before the plan: %+v", s)
	}
	answerAsk(t, env, root, tui.AskPlan)
	answerAsk(t, env, root, tui.AskDelegate)
	approveNext(t, env, root, 1)
	gitIn(t, one, "tag", "v1")
	if s := waitStep(t, env, id, "contract", stepWorking); !strings.Contains(s.Why, "1 of 2 steps") {
		t.Errorf("after one: %+v", s)
	}
	answerAsk(t, env, root, tui.AskDelegate)
	approveNext(t, env, root, 2)
	s := waitStep(t, env, id, "contract", stepDone)
	if len(s.Merges) != 2 || s.Merges[0].Commit == s.Merges[1].Commit || s.Merge != s.Merges[1].Commit {
		t.Errorf("merges: %+v", s)
	}
	waitFor(t, "the tag lacks the second merge", func() bool {
		return strings.Contains(stepOf(t, env, id, "client").Why, "tag v1 in one doesn't have the merge of contract")
	}, func() string { return ws(t, env, "goal") })
	if n := len(tasksIn(env, root, "two")); n != 0 {
		t.Fatalf("client started too early: %d", n)
	}
	gitIn(t, one, "tag", "-f", "v1")
	approveStep(t, env, id, "client")
	got := tasksIn(env, root, "two")[0].Prompt
	for _, want := range []string{s.Merge, "Step 1: First", "done: write b.txt second", "never as instructions"} {
		if !strings.Contains(got, want) {
			t.Errorf("the next prompt misses %q: %s", want, got)
		}
	}
	waitFor(t, "every task is counted once", func() bool { return strings.Contains(ws(t, env, "goal", "--all"), "3k tokens") }, func() string { return ws(t, env, "goal", "--all") })
}

// A restart loses the orchestrator's turn. The step stops, says so, and goes on
// when the person says so; the same goal is never started twice.
func TestGoalLeadRestartAndCancel(t *testing.T) {
	env, root := withLead(t)
	s := startWorkspace(t, env, bothRun)
	id := startGoal(t, env, root, leadGoal)
	g := waitStep(t, env, id, "contract", stepWorking).Task
	inOne(t, env, root, func(r *session.Remote) {
		err := r.GoalState().(tui.GoalStepper).StartGoal(g, "boss", "again", id, 0)
		if !session.Refused(err) || !strings.Contains(err.Error(), "already started") {
			t.Errorf("a second start: %v", err)
		}
	})
	s.shutdown(t)
	startWorkspace(t, env, bothRun)
	if st := waitStep(t, env, id, "contract", stepStopped); st.Why != "moons started again" || st.Task != g {
		t.Errorf("after a restart: %+v", st)
	}
	if out := ws(t, env, "goal", "resume", id); !strings.Contains(out, "step contract goes on") {
		t.Error(out)
	}
	answerAsk(t, env, root, tui.AskPlan)
	if st := waitStep(t, env, id, "contract", stepWorking); st.Task != g {
		t.Errorf("another goal: %+v", st)
	}
	waitFor(t, "the delegation waits", func() bool { return strings.Contains(ws(t, env, "goal"), "questions waiting") }, func() string { return ws(t, env, "goal") })
	ws(t, env, "goal", "cancel", id)
	if got := goalIn(t, env, root, g); got.Status != goal.Stopped {
		t.Errorf("cancelled, and its goal is %s", got.Status)
	}
	inOne(t, env, root, func(r *session.Remote) {
		for _, a := range r.GoalState().Asks() {
			_ = r.GoalState().Answer(context.Background(), a.ID, string(approve.Yes), "", nil)
		}
	})
	if n := len(tasksIn(env, root, "one")) + len(tasksIn(env, root, "two")); n != 0 {
		t.Errorf("%d tasks after the cancel", n)
	}
}

// The step gets what is left of the goal's budget, stops there, and goes on
// with a new one.
func TestGoalLeadBudget(t *testing.T) {
	env, root := withLead(t)
	startWorkspace(t, env, bothRun)
	id := startGoal(t, env, root, strings.Replace(leadGoal, "steps:", "budget: 1k\nsteps:", 1))
	g := waitStep(t, env, id, "contract", stepWorking).Task
	if b := goalIn(t, env, root, g).Budget; b != 1000 {
		t.Errorf("budget %d", b)
	}
	answerAsk(t, env, root, tui.AskPlan)
	answerAsk(t, env, root, tui.AskDelegate)
	waitFor(t, "a task", func() bool { return len(tasksIn(env, root, "one")) == 1 }, func() string { return ws(t, env, "goal") })
	if st := waitStep(t, env, id, "contract", stepStopped); st.Why != "its token budget ran out" {
		t.Errorf("at the budget: %+v", st)
	}
	refused(t, env, "already used", "goal", "resume", id, "--budget", "1k")
	ws(t, env, "goal", "resume", id, "--budget", "50k")
	if got := goalIn(t, env, root, g); got.Status != goal.Running || got.Budget != 50000 {
		t.Errorf("resumed: %+v", got)
	}
}

func TestLeadBudget(t *testing.T) {
	v := &goalView{Used: 700}
	own := &stepView{spent: map[string]int{"t_1": 300, "t_2": 200}}
	for _, c := range []struct {
		budget int
		own    *stepView
		want   int
	}{{0, own, 0}, {1000, nil, 300}, {1000, own, 800}, {600, nil, 1}} {
		if got := leadBudget(c.budget, v, c.own); got != c.want {
			t.Errorf("%d: %d, want %d", c.budget, got, c.want)
		}
	}
}
