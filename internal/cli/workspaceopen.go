package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/workspace"
)

// workspaceOpen is `moons workspace open [--root dir]` (US-57, ADR 0016): one
// screen for the projects that `moons workspace serve` runs. Leaving it stops
// nothing.
func (a *App) workspaceOpen(args []string) int {
	flags := flag.NewFlagSet("workspace open", flag.ContinueOnError)
	flags.SetOutput(a.Stderr)
	root := flags.String("root", "", i18n.T("the workspace folder (default: the current one)"))
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		a.errorf(i18n.T("usage: moons workspace open [--root dir]"))
		return ExitInvalid
	}
	dir := a.workspaceDir(*root)
	found, ok := a.openWorkspace(dir)
	if !ok {
		return ExitInvalid
	}
	named, _ := moonspec.LoadWorkspace(dir) // openWorkspace read it just now
	log, closeLog := a.logger()
	defer closeLog()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := tui.WorkspaceConfig{Name: named.ID, ASCII: a.asciiOnly()}
	cfg.Attention, cfg.Problem = a.attention()
	quiet := *a // what runs behind the screen must not write on it
	quiet.Stdout, quiet.Stderr = io.Discard, io.Discard
	projects := map[string]*workspace.Project{}
	why := map[string]string{} // why a project can't be opened at all
	for _, p := range found {
		cfg.Projects = append(cfg.Projects, p.ID)
		projects[p.ID] = p
		if why[p.ID] = whyNot(p); why[p.ID] != "" {
			continue
		}
		if state, ok := quiet.inProject(p).projectState(true); ok && len(state.Moons) == 0 {
			why[p.ID] = i18n.T("it has no moons")
		}
	}
	cfg.Read = func() tui.WorkspaceRecords { return quiet.workspaceRecords(ctx, dir, found) }
	cfg.Open = func(id string) (*tui.WorkspaceSession, error) {
		if why[id] != "" {
			return nil, errors.New(termtext.Clean(why[id]))
		}
		rem, err := quiet.openProject(projects[id])
		if err != nil {
			return nil, err
		}
		// Attached by the project's name, which is never empty: leaving an
		// attached app cancels nothing.
		opts := append(session.Options(ctx, rem), tui.WithAttached(id), tui.WithUI(tui.UIMission, cfg.ASCII))
		return &tui.WorkspaceSession{App: tui.New(rem.Moons(), opts...), Done: rem.Done(), Close: func() { rem.Close() }}, nil
	}
	model := tui.NewWorkspace(cfg)
	defer model.Close()
	run := a.RunProgram
	if run == nil {
		run = func(m tea.Model) error {
			_, err := tea.NewProgram(m).Run()
			return err
		}
	}
	if err := run(model); err != nil {
		log.Error("workspace screen", "err", err.Error())
		a.errorf(err.Error())
		return ExitError
	}
	fmt.Fprintln(a.Stdout, i18n.T("left the workspace screen; what runs goes on"))
	return ExitOK
}

// workspaceRecords reads the projects' branches and the goals that run.
func (a *App) workspaceRecords(ctx context.Context, dir string, found []*workspace.Project) tui.WorkspaceRecords {
	r := tui.WorkspaceRecords{Branches: map[string]string{}}
	for _, p := range found {
		if !p.OK() {
			continue
		}
		if st, err := p.Git().State(ctx); err == nil {
			r.Branches[p.ID] = st.Branch
		}
	}
	list, _ := workspace.GoalsOf(a.Env.LogDir, dir).List()
	for _, g := range list {
		if g.Status != workspace.GoalRunning {
			continue
		}
		v := a.lookGoal(ctx, g, found, false)
		out := tui.WorkspaceGoal{ID: g.ID, Title: g.Title, Tokens: goalSpent(v)}
		for _, s := range v.Views {
			state, more := stepText(v, s)
			if (s.State == stepReview || s.State == stepWorking) && !s.lead {
				more = "" // Enter leads there
			}
			if s.State == stepDone && !s.Gone {
				out.Done++
			}
			out.Steps = append(out.Steps, tui.WorkspaceStep{Name: s.Name, Project: s.Project, Moon: s.Moon, Task: s.Task, Tasks: s.Tasks,
				Status: state, Why: strings.ReplaceAll(more, "\n", " "), State: stepStatus(s)})
		}
		r.Goals = append(r.Goals, out)
	}
	return r
}

func goalSpent(v goalView) string {
	if v.Budget > 0 {
		return i18n.Sprintf("%s of %s tokens", goal.FormatTokens(v.Used), goal.FormatTokens(v.Budget))
	}
	return i18n.Sprintf("%s tokens", goal.FormatTokens(v.Used))
}

// stepStatus is a step's state as Mission Control marks it.
func stepStatus(s stepView) mission.Status {
	switch s.State {
	case stepWorking:
		return mission.StatusWorking
	case stepReview:
		return mission.StatusReportReady
	case stepPaused:
		return mission.StatusPaused
	case stepStopped:
		return mission.StatusFailed
	case stepUnsure:
		return mission.StatusUnknown
	case stepDone:
		if s.Gone {
			return mission.StatusFailed
		}
		return mission.StatusApproved
	}
	return mission.StatusIdle
}
