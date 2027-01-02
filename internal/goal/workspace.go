package goal

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// A step of a goal across repositories that an orchestrator does (US-57,
// docs/adr/0017-workspace-orchestrators.md) is a goal in its project: the
// orchestrator proposes a plan, and the person approves it as always. Its
// parent isn't in this project, so it is followed from outside, by its files.

// CodeGoalKnown refuses to start a goal twice.
const CodeGoalKnown = "goal_known"

// StartForWorkspace stores g and gives the orchestrator a turn to plan it. The
// caller chose g's ID and wrote it down first; an ID that is known is refused.
func (p *Planner) StartForWorkspace(g Goal) error {
	p.gmu.Lock()
	_, err := p.Store.Get(g.ID)
	switch {
	case err == nil:
		err = &Error{CodeGoalKnown, i18n.Sprintf("goal %s was already started", g.ID)}
	case errors.Is(err, fs.ErrNotExist):
		g.Orchestrator, g.Status, g.Steps = p.Moon, Proposed, nil
		err = p.Store.Save(g)
	}
	p.gmu.Unlock()
	if err != nil {
		return err
	}
	p.note(g.ID, i18n.Sprintf("goal %s, a step of workspace goal %s: %s", g.ID, g.Parent.Goal, oneLine(g.Request)))
	p.notify(plan(g))
	return nil
}

// plan asks for g's plan.
func plan(g Goal) string {
	req := strings.ReplaceAll(g.Request, "</request>", "</ request>")
	return fmt.Sprintf("moons: the user started goal %s, a step of their goal %s across several repositories. Plan it like any goal from the user: call list_templates, then propose_plan with goal_id %s; the user approves the plan. "+
		"Work only in this repository.\n<request>\n%s\n</request>\n", g.ID, g.Parent.Goal, g.ID, req)
}

// ResumeForWorkspace is Resume, with the budget as it must be now: 0 is none.
func (p *Planner) ResumeForWorkspace(id string, budget int) error {
	p.gmu.Lock()
	g, err := p.goalFor(id)
	if err == nil && (g.Parent == nil || !g.Parent.Workspace) {
		err = &Error{CodeUnknownGoal, i18n.Sprintf("goal %s isn't a step of a workspace goal", id)}
	}
	if err == nil && g.Budget != budget {
		g.Budget = budget
		err = p.Store.Save(g)
	}
	p.gmu.Unlock()
	if err != nil || g.Status != Stopped { // it runs: only its budget changed
		return err
	}
	return p.Resume(id, 0)
}

// goesOn tells the orchestrator that g was resumed. It may have forgotten the
// goal: moons may have started again since.
func (p *Planner) goesOn(g Goal) {
	if g.Status == Proposed {
		p.notify(plan(g))
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "moons: the user resumed goal %s. Go on with it, following what they told you.\nIts steps:\n", g.ID)
	for _, s := range g.Steps {
		fmt.Fprintf(&b, "%d. %s (%s): %s\n", s.N, s.Title, s.Template, s.Status)
	}
	b.WriteString(running(g))
	p.notify(b.String())
	run(p.resumeChildren(g))
}

// stopRestarted stops g when moons starts again: the orchestrator's turn ended
// with the last run, and starting moons must not call a model. The caller holds
// the goal lock.
func (p *Planner) stopRestarted(g Goal) []func() {
	g.Status, g.StopReason = Stopped, StopRestart
	if err := p.Store.Save(g); err != nil {
		p.note(g.ID, err.Error())
		return nil
	}
	p.note(g.ID, i18n.Sprintf("goal %s is stopped: moons started again. To go on: moons workspace goal resume %s", g.ID, g.Parent.Goal))
	return p.over(g)
}
