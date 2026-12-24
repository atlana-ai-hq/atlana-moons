package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/budget"
	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/workflow"
)

func overviewApp(t *testing.T) (*overviewReader, string) {
	t.Helper()
	a := &App{}
	a.Env.Cwd = t.TempDir()
	return &overviewReader{a: a, roles: &appRoles{a: a, stores: map[string]*store.Store{}}}, a.tasksDir().Dir
}

func goalN(n int) string { return fmt.Sprintf("g_%012x", n) }

func TestOverviewEmptyProject(t *testing.T) {
	r, state := overviewApp(t)
	o := r.read()
	if !o.Goals.Read || !o.Runs.Read || !o.Pauses.Read || !o.Alerts.Read || len(o.Goals.Items)+len(o.Runs.Items) != 0 || o.At.IsZero() {
		t.Errorf("%+v", o)
	}
	if o.Budget.Read { // no session, no ledger: unread, not "nothing used"
		t.Errorf("budget %+v", o.Budget)
	}
	if _, err := os.Stat(state); err == nil {
		t.Error("reading made files")
	}
}

func TestOverviewGoals(t *testing.T) {
	r, _ := overviewApp(t)
	st := r.a.goalsDir()
	save := func(g goal.Goal) {
		t.Helper()
		if err := st.Save(g); err != nil {
			t.Fatal(err)
		}
	}
	for i := range overviewFinished + 3 {
		save(goal.Goal{ID: goalN(100 + i), Status: goal.Done})
	}
	save(goal.Goal{ID: goalN(1), Orchestrator: "lead", Request: strings.Repeat("é", 500), Status: goal.Stopped, StopReason: "budget", Budget: 100, Spent: map[string]int{"t_a": 60, "t_b": 50},
		Parent: &goal.Ref{Goal: goalN(2), Step: 3}, Steps: []goal.Step{{N: 1, Title: "One", Template: "dev", Prompt: "the long prompt", Status: goal.StepDone, TaskID: "t_a"}, {N: 2, Title: "Two", Template: "sub", Status: goal.Skipped, GoalID: goalN(5), Failures: 1}}})
	o := r.read()
	if !o.Goals.Read || o.Goals.More != 3 || len(o.Goals.Items) != overviewFinished+1 {
		t.Fatalf("read %v, %d goals, %d more", o.Goals.Read, len(o.Goals.Items), o.Goals.More)
	}
	find := func(o mission.Overview) (g mission.Goal) {
		for _, x := range o.Goals.Items {
			if x.ID == goalN(1) {
				g = x
			}
		}
		return g
	}
	g := find(o)
	if g.Status != "stopped" || g.StopReason != "budget" || g.Spent != 110 || g.Parent != goalN(2) || g.ParentStep != 3 || len([]rune(g.Request)) != overviewText {
		t.Errorf("goal %+v", g)
	}
	if len(g.Steps) != 2 || g.Steps[0] != (mission.Step{N: 1, Title: "One", Moon: "dev", Status: "done", Task: "t_a"}) || g.Steps[1] != (mission.Step{N: 2, Title: "Two", Moon: "sub", Status: "skipped", Goal: goalN(5), Failures: 1}) {
		t.Errorf("steps %+v", g.Steps)
	}
	// A change shows, and a broken record makes the part unread, not empty.
	save(goal.Goal{ID: goalN(1), Status: goal.Running})
	bad := filepath.Join(st.Dir, "goals", goalN(9))
	_ = os.MkdirAll(bad, 0o700)
	if err := os.WriteFile(filepath.Join(bad, "goal.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	o = r.read()
	if o.Goals.Read || !strings.Contains(o.Goals.Err, goalN(9)) || find(o).Status != "running" {
		t.Errorf("read %v err %q goal %+v", o.Goals.Read, o.Goals.Err, find(o))
	}
	if !o.Runs.Read {
		t.Error("one bad goal hid the workflows")
	}
}

func TestOverviewGate(t *testing.T) {
	r, _ := overviewApp(t)
	st := r.a.workflowStore()
	def := &moonspec.Workflow{Name: "ship", Steps: []moonspec.WorkflowStep{{ID: "test", Op: "go.test"}, {ID: "ok", Needs: []string{"test"}, Gate: "Ship it?"}}}
	run := workflow.Run{V: 1, ID: "w_0123456789ab", Workflow: "ship", Digest: def.Digest(), Chat: "lead", Status: workflow.Waiting, CreatedAt: time.Now(),
		Steps: []workflow.Step{{ID: "test", Status: workflow.StepDone}, {ID: "ok", Status: workflow.StepWaiting, Approval: "a_1"}}}
	if err := st.SaveSpec(run.ID, def); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(run); err != nil {
		t.Fatal(err)
	}
	o := r.read()
	if !o.Runs.Read || len(o.Runs.Items) != 1 {
		t.Fatalf("%+v", o.Runs)
	}
	w := o.Runs.Items[0]
	if w.Status != "waiting" || w.Chat != "lead" || w.Steps[1] != (mission.RunStep{ID: "ok", Status: "waiting", Approval: "a_1", Question: "Ship it?"}) {
		t.Errorf("%+v", w)
	}
}

func TestOverviewBudgetAndPauses(t *testing.T) {
	r, state := overviewApp(t)
	r.a.ledger = budget.Open(state, budget.Limits{MaxTokens: 10, MaxCalls: 3}, nil)
	st := store.New(state)
	r.roles.stores["dev"], r.roles.stores["lead"] = st, st
	if err := st.Pause("dev", store.Pause{By: "watcher", Reason: "a key", TS: time.Now()}); err != nil {
		t.Fatal(err)
	}
	o := r.read()
	if !o.Budget.Read || o.Budget.Items[0] != (mission.Budget{MaxTokens: 10, MaxCalls: 3}) {
		t.Errorf("budget %+v", o.Budget)
	}
	if len(o.Pauses.Items) != 1 || o.Pauses.Items[0] != (mission.Pause{Moon: "dev", By: "watcher", Reason: "a key"}) {
		t.Errorf("pauses %+v", o.Pauses)
	}
}
