package mission

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func drawTasks(list []TaskNode) string {
	var out []string
	for _, t := range list {
		s := t.ID
		if len(t.Fixes) > 0 {
			s += "(" + drawTasks(t.Fixes) + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func drawGoals(list []GoalNode) string {
	var out []string
	for _, g := range list {
		out = append(out, fmt.Sprintf("%s[%s|%s]", g.ID, drawTasks(g.Tasks), drawGoals(g.Goals)))
	}
	return strings.Join(out, " ")
}

func TestFleetPlacesWorkByItsRecords(t *testing.T) {
	task := func(id, kind, parent, goal string) Agent {
		return Agent{ID: id, Kind: KindTask, Goal: goal, Facts: TaskFacts{ParentKind: kind, Parent: parent}}
	}
	goal := func(id, orch, status, parent string) GoalView {
		return GoalView{Goal: Goal{ID: id, Orchestrator: orch, Status: status, Parent: parent}}
	}
	st := State{
		Active: []Agent{
			task("mine", "user", "", ""), task("fix", "fix", "mine", ""), task("late", "fix", "over", ""),
			task("step", "goal", "g1", "g1"), task("sub", "goal", "g2", "g2"), task("left", "goal", "g3", "g3"),
			task("lost", "goal", "g9", "g9"), task("run", "workflow", "w1", ""), task("bare", "", "", ""),
			task("c1", "fix", "c2", ""), task("c2", "fix", "c1", ""),
		},
		Goals: Part[GoalView]{Items: []GoalView{
			goal("g1", "lead", "done", ""), goal("g2", "sub-lead", "running", "g1"), goal("g3", "lead", "stopped", ""),
			goal("g4", "lead", "done", ""), goal("g5", "gone", "proposed", "g-unread"),
			goal("x1", "lead", "running", "x2"), goal("x2", "lead", "running", "x1"), goal("y", "lead", "done", "y"),
		}},
	}
	f := st.Fleet()
	for name, c := range map[string][2]string{
		// g1 ended, but its sub-goal goes on; g4 and y ended with nothing open.
		"lead": {drawGoals(f.Goals["lead"]), "g1[step|g2[sub|]] g3[left|] x1[|x2[|]]"},
		"gone": {drawGoals(f.Goals["gone"]), "g5[|]"},
		"sub":  {drawGoals(f.Goals["sub-lead"]), ""}, // under g1, not twice
		"mine": {drawTasks(f.Yours), "mine(fix)"},
		"rest": {drawTasks(f.Others), "late lost run bare c1(c2)"},
	} {
		if c[0] != c[1] {
			t.Errorf("%s: %q, want %q", name, c[0], c[1])
		}
	}
	all := drawGoals(slices.Concat(f.Goals["lead"], f.Goals["gone"])) + drawTasks(f.Yours) + drawTasks(f.Others)
	for _, a := range st.Active {
		if n := strings.Count(all, a.ID); n != 1 && a.ID != "sub" {
			t.Errorf("%s is listed %d times", a.ID, n)
		}
	}
	if f := (State{}).Fleet(); len(f.Goals)+len(f.Yours)+len(f.Others) != 0 {
		t.Errorf("empty: %+v", f)
	}
}
