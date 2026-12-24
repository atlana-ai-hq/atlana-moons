package tui

import (
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// /approve names the commit of the last update this terminal showed.
func TestApprovalSendsTheCommitShown(t *testing.T) {
	d := &fakeDelegator{tasks: []Moon{newTask("t_aaaaaaaaaaaa", "moon-b-dev", "working")}}
	m, _ := delegateModel(d)
	reports := func(commit string) {
		m.Update(taskUpdateMsg{TaskUpdate{ID: "t_aaaaaaaaaaaa", Moon: "moon-b-dev", Status: "reported", Chat: "moon-a-ui", Pending: true,
			Report: &TaskReport{Reply: "done", Commit: commit}, Facts: mission.TaskFacts{Commit: commit}}})
	}
	for _, commit := range []string{"c1", "c2"} {
		reports(commit)
		m.ta.Reset()
		typeText(m, "/approve t_aaaaaaaaaaaa")
		_, cmd := m.Update(press("enter"))
		reports("late") // arrives after Enter: the answer isn't about it
		runAfter(m, cmd)
		if d.commit != commit {
			t.Errorf("approved %q, shown %q", d.commit, commit)
		}
	}
}
