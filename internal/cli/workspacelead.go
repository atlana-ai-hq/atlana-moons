package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/workspace"
)

// A step that a project's orchestrator does (US-57, ADR 0017) is a goal in that
// project. Here it is only read: its goal, its sub-goals and their tasks.

var errNoSteps = i18n.Sentinel("this server can't do that; start the workspace again with this version of moons")

func errOldServer() error { return errNoSteps }

// all is every merge of the step.
func (v *stepView) all() []workspace.GoalMerge {
	if v.lead {
		return v.Merges
	}
	return []workspace.GoalMerge{{Task: v.Task, Commit: v.Merge, Into: v.Into}}
}

// lookLead reads where s, an orchestrator's step, stands. Merges that were
// written down stay, also when their task was pruned since.
func (a *App) lookLead(s workspace.GoalStep, p *workspace.Project, v stepView) stepView {
	v.lead, v.Merges = true, s.Merges
	there := a.inProject(p)
	g, err := there.goalsDir().Get(s.Task)
	if err != nil {
		switch {
		case !errors.Is(err, fs.ErrNotExist):
			v.State, v.Why = stepUnsure, err.Error()
		case s.Done:
			v.State, v.Merge, v.Into = stepDone, s.Merge, s.Into
		case s.Started:
			v.State, v.Why = stepStopped, i18n.T("its goal isn't there any more")
		case s.Held != "":
			v.State, v.Why = stepStopped, s.Held
		default:
			v.State = stepUnsure
		}
		return v
	}
	v.exists, v.spent = true, g.Spent
	merged := map[string]bool{}
	for _, m := range v.Merges {
		merged[m.Task] = true
	}
	v.Merges = append([]workspace.GoalMerge(nil), v.Merges...)
	var report strings.Builder
	lost := ""
	var walk func(g goal.Goal, depth int)
	walk = func(g goal.Goal, depth int) {
		for _, st := range g.Steps {
			fmt.Fprintf(&report, "Step %d: %s\n", st.N, st.Title)
			if st.GoalID != "" && depth < goal.MaxDepth {
				if sub, err := there.goalsDir().Get(st.GoalID); err == nil {
					walk(sub, depth+1)
				} else if st.Status == goal.StepDone {
					lost = st.GoalID
				}
			}
			if st.TaskID == "" {
				continue
			}
			v.Tasks = append(v.Tasks, st.TaskID)
			t, err := there.tasksDir().Load(st.TaskID)
			if err != nil {
				if st.Status == goal.StepDone && !merged[st.TaskID] {
					lost = st.TaskID
				}
				continue
			}
			if t.Report != "" {
				report.WriteString(t.Report + "\n")
			}
			if t.Status == task.Paused && t.Report == "" {
				v.paused = append(v.paused, t.ID)
			}
			commit, into := t.Merge, t.Into
			if t.ResolvedBy != "" { // its work came in with the resolver's merge
				if r, err := there.tasksDir().Load(t.ResolvedBy); err == nil {
					commit, into = r.Merge, r.Into
				} else {
					lost = t.ResolvedBy
				}
			}
			if t.Status == task.Approved && commit != "" && !merged[t.ID] {
				merged[t.ID] = true
				v.Merges = append(v.Merges, workspace.GoalMerge{Task: t.ID, Commit: commit, Into: into})
			}
		}
	}
	walk(g, 1)
	v.report = report.String()
	over := 0
	for _, st := range g.Steps {
		if st.Status == goal.StepDone || st.Status == goal.Skipped {
			over++
		}
	}
	switch g.Status {
	case goal.Proposed:
		v.State, v.Why = stepWorking, i18n.T("its plan comes first, and waits for you")
	case goal.Running:
		v.State, v.Why = stepWorking, i18n.Sprintf("%d of %d steps", over, len(g.Steps))
	case goal.Done:
		v.State = stepDone
		if n := len(v.Merges); n > 0 {
			v.Merge, v.Into = v.Merges[n-1].Commit, v.Merges[n-1].Into
		} else {
			v.Why = i18n.T("it changed nothing, so there is no merge")
		}
		if lost != "" && !s.Done { // approved, and nobody wrote down what it merged
			v.State, v.Why = stepUnsure, i18n.Sprintf("it can't be told what %s merged", lost)
		}
	default:
		v.State = stepStopped
		switch g.StopReason {
		case goal.StopBudget:
			v.Why = i18n.T("its token budget ran out")
		case goal.StopRestart:
			v.Why = i18n.T("moons started again")
		case goal.StopParent:
			v.Why = i18n.T("it was stopped")
		default:
			v.Why = i18n.T("a step of it was rejected or failed twice; tell its orchestrator what to do")
		}
	}
	return v
}

// leadBudget is what an orchestrator's step may use in all: what the goal's
// budget leaves, and what the step itself used. 0 is no budget.
func leadBudget(budget int, v *goalView, own *stepView) int {
	if budget == 0 {
		return 0
	}
	left := budget - v.Used
	if own != nil {
		for _, n := range own.spent {
			left += n
		}
	}
	return max(left, 1)
}

// leadResume is an orchestrator's step to go on with, and its budget.
type leadResume struct {
	stepView
	budget int
}

func (a *App) resumeLead(p *workspace.Project, l leadResume) error {
	rem, err := a.openProject(p)
	if err != nil {
		return err
	}
	defer rem.Close()
	st, ok := rem.GoalState().(tui.GoalStepper)
	if !ok {
		return errOldServer()
	}
	if err := st.ResumeStep(l.Task, l.budget); err != nil {
		return err
	}
	for _, id := range l.paused { // only what a restart paused
		if by, is := a.inProject(p).tasksDir().Moon(id).Paused(a.taskMoon(p, id)); is && by.By == "restart" {
			err = errors.Join(err, rem.Delegator().Resume(context.Background(), id))
		}
	}
	return err
}

func (a *App) taskMoon(p *workspace.Project, id string) string {
	t, _ := a.inProject(p).tasksDir().Load(id)
	return t.Moon
}

// stopLead stops an orchestrator's step: first its goal, so that it starts
// nothing else, then its tasks that work.
func stopLead(rem *session.Remote, v stepView) error {
	st, ok := rem.GoalState().(tui.GoalStepper)
	if !ok {
		return errOldServer()
	}
	err := st.StopGoal(v.Task)
	for _, t := range rem.Delegator().Tasks() {
		run, ok := t.(interface{ TaskStatus() string })
		if !ok {
			continue
		}
		for _, id := range v.Tasks {
			if t.Name() == id && (run.TaskStatus() == string(task.Working) || run.TaskStatus() == string(task.Paused)) {
				err = errors.Join(err, rem.Delegator().Cancel(context.Background(), id))
			}
		}
	}
	return err
}
