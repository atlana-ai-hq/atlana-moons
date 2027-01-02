package cli

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/workspace"
)

func (a *App) workspaceGoalUsage() int {
	a.errorf(i18n.T("usage: moons workspace goal [<goal>] [--all] [--json] | check <file> | start <file> [--yes] | resume <goal> [step] [--budget 300k|none] | cancel <goal>   (each takes --root dir)"))
	return ExitInvalid
}

// workspaceGoal is `moons workspace goal …` (US-56, ADR 0015): a goal whose
// steps a person wrote, each in one repository. `moons workspace serve`
// starts them; these commands only write down what the person wants.
func (a *App) workspaceGoal(args []string) int {
	verb := ""
	if len(args) > 0 {
		switch args[0] {
		case "check", "start", "resume", "cancel":
			verb, args = args[0], args[1:]
		}
	}
	flags := flag.NewFlagSet("workspace goal "+verb, flag.ContinueOnError)
	flags.SetOutput(a.Stderr)
	root := flags.String("root", "", i18n.T("the workspace folder (default: the current one)"))
	all, asJSON, yes, budget := new(bool), new(bool), new(bool), new(string)
	switch verb {
	case "":
		flags.BoolVar(all, "all", false, i18n.T("also list goals that are done or cancelled"))
		flags.BoolVar(asJSON, "json", false, i18n.T("print JSON"))
	case "start":
		flags.BoolVar(yes, "yes", false, i18n.T("don't ask before starting"))
	case "resume":
		flags.StringVar(budget, "budget", "", i18n.T("a new token budget, such as 300k, or none"))
	}
	var names []string
	for rest := args; ; { // flags may come before or after the names
		if err := flags.Parse(rest); err != nil {
			return a.workspaceGoalUsage()
		}
		if flags.NArg() == 0 {
			break
		}
		names, rest = append(names, flags.Arg(0)), flags.Args()[1:]
	}
	most := map[string]int{"resume": 2}[verb]
	if len(names) > max(1, most) || verb != "" && len(names) == 0 {
		return a.workspaceGoalUsage()
	}
	dir := a.workspaceDir(*root)
	found, ok := a.openWorkspace(dir)
	if !ok {
		return ExitInvalid
	}
	goals := workspace.GoalsOf(a.Env.LogDir, dir)
	switch verb {
	case "check", "start":
		g, ok := a.goalFromFile(names[0], found)
		if !ok {
			return ExitInvalid
		}
		a.printPlan(g)
		if verb == "check" {
			fmt.Fprintln(a.Stdout, i18n.T("The file is fine. Nothing was started."))
			return ExitOK
		}
		return a.goalStart(goals, g, *yes)
	case "resume":
		return a.goalResume(goals, found, names, *budget)
	case "cancel":
		return a.goalCancel(goals, found, names[0])
	}
	return a.goalShow(goals, found, names, *all, *asJSON)
}

// goalFromFile reads a goal file and checks it against the workspace.
func (a *App) goalFromFile(file string, found []*workspace.Project) (workspace.Goal, bool) {
	if !filepath.IsAbs(file) {
		file = filepath.Join(a.Env.Cwd, file)
	}
	w, order, issues := moonspec.LoadWorkspaceGoal(file)
	g := workspace.Goal{V: 1, ID: goal.NewID(), Status: workspace.GoalRunning, Repositories: map[string]string{}}
	bad := func(field, msg string) {
		issues = append(issues, moonspec.Issue{File: file, Field: field, Code: moonspec.CodeGoalInvalid, Message: msg})
	}
	if w != nil {
		g.Title = strings.TrimSpace(w.Title)
		if w.Budget != nil {
			n, err := goal.ParseTokens(fmt.Sprint(w.Budget))
			if err != nil {
				bad("budget", err.Error())
			}
			g.Budget = n
		}
		needed := map[string]bool{}
		for _, s := range w.Steps {
			for _, n := range s.Needs {
				needed[n.Step] = true
			}
		}
		moons := map[string]map[string]moonspec.Loaded{}
		for _, name := range order {
			s := w.Steps[name]
			project, moon, _ := strings.Cut(s.Moon, "/")
			g.Steps = append(g.Steps, workspace.GoalStep{Name: name, Project: project, Moon: moon, Prompt: s.Prompt, Needs: s.Needs})
			step := &g.Steps[len(g.Steps)-1]
			field := "steps." + name + ".moon"
			i := slices.IndexFunc(found, func(p *workspace.Project) bool { return p.ID == project })
			if i < 0 {
				bad(field, i18n.Sprintf("there is no project %s in this workspace", project))
				continue
			}
			p := found[i]
			if why := whyNot(p); why != "" {
				bad(field, i18n.Sprintf("project %s can't be used: %s", project, why))
				continue
			}
			g.Repositories[project] = p.RepositoryID
			if moons[project] == nil {
				moons[project] = map[string]moonspec.Loaded{}
				res, err := moonspec.Load(a.inProject(p).roots(""))
				if err != nil {
					bad(field, err.Error())
					continue
				}
				for _, m := range res.Moons {
					moons[project][m.Moon.Name] = m
				}
			}
			m, ok := moons[project][moon]
			switch {
			case !ok:
				bad(field, i18n.Sprintf("there is no moon named %s in project %s", moon, project))
			case !m.Valid:
				bad(field, i18n.Sprintf("%s has an invalid moon file (run `moons validate`)", s.Moon))
			case m.Moon.EffectiveRole() == moonspec.RoleOrchestrator && m.Moon.RoleEnforced():
				step.Lead = true
			case m.Moon.EffectiveRole() != moonspec.RoleWorker:
				bad(field, i18n.Sprintf("%s is a %s; a step needs a worker or an orchestrator", s.Moon, m.Moon.RoleName()))
			case needed[name] && !task.ChangesFiles(m.Moon):
				bad(field, i18n.Sprintf("another step waits for its merge, and %s can't change files", s.Moon))
			}
		}
	}
	for _, is := range issues {
		a.errorf(termtext.Clean(is.String()))
	}
	return g, len(issues) == 0
}

// printPlan shows all that the person confirms: also the whole prompts, for
// the file may be someone else's draft.
func (a *App) printPlan(g workspace.Goal) {
	say := func(s string) { fmt.Fprintln(a.Stdout, termtext.Clean(s)) }
	say(g.Title)
	if g.Budget > 0 {
		say(i18n.Sprintf("budget: %s tokens for all steps together", goal.FormatTokens(g.Budget)))
	} else {
		say(i18n.T("budget: none of its own; each project's budget counts"))
	}
	for _, s := range g.Steps {
		say("")
		when := i18n.T("starts at once")
		if len(s.Needs) > 0 {
			var n []string
			for _, need := range s.Needs {
				if need.Tag != "" {
					n = append(n, i18n.Sprintf("%s in tag %s", need.Step, need.Tag))
				} else {
					n = append(n, need.Step)
				}
			}
			when = i18n.Sprintf("starts after the merge of: %s", strings.Join(n, ", "))
		}
		say(fmt.Sprintf("%s · %s/%s · %s", s.Name, s.Project, s.Moon, when))
		if s.Lead {
			say("    " + i18n.T("(an orchestrator: it proposes a plan first, and you approve it)"))
		}
		for line := range strings.Lines(strings.TrimSpace(s.Prompt)) {
			say("    " + strings.TrimRight(line, "\r\n"))
		}
	}
	say("")
}

func (a *App) goalStart(goals workspace.Goals, g workspace.Goal, yes bool) int {
	if !yes && !a.confirm(i18n.T("Steps start by themselves, and every merge waits for you. Start? [y/N] ")) {
		fmt.Fprintln(a.Stdout, i18n.T("Nothing was started."))
		return ExitOK
	}
	g.CreatedAt = a.now().UTC()
	g.UpdatedAt = g.CreatedAt
	if err := goals.Save(g); err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("goal %s is ready: `moons workspace serve` starts its steps. Follow it with `moons workspace goal`", g.ID))
	return ExitOK
}

// changeGoal runs change on goal id as it stands, alone.
func (a *App) changeGoal(goals workspace.Goals, found []*workspace.Project, id string, change func(g *workspace.Goal, v goalView) bool) bool {
	ctx, cancel := context.WithTimeout(context.Background(), goalsWait)
	defer cancel()
	lock, err := goals.Lock(ctx)
	if err != nil {
		a.errorf(err.Error())
		return false
	}
	defer lock.Close()
	g, err := goals.Get(id)
	if err != nil {
		a.errorf(err.Error())
		return false
	}
	if g.Status != workspace.GoalRunning {
		a.errorf(i18n.Sprintf("goal %s is over (%s)", id, goalStatus(g.Status)))
		return false
	}
	v := a.lookGoal(context.Background(), g, found, true)
	g.Spent = v.Spent
	if !change(&g, v) {
		return false
	}
	g.UpdatedAt = a.now().UTC()
	if err = lock.Check(); err == nil {
		err = goals.Save(g)
	}
	if err != nil {
		a.errorf(err.Error())
		return false
	}
	return true
}

// keepSpent writes down what task id used in its goal, before its folder goes.
func (a *App) keepSpent(dir string, p *workspace.Project, id string) bool {
	t, err := a.inProject(p).tasksDir().Load(id)
	if err != nil || t.Parent.Kind != task.KindWorkspaceGoal {
		return true
	}
	goals := workspace.GoalsOf(a.Env.LogDir, dir)
	if g, err := goals.Get(t.Parent.ID); err != nil || g.Status != workspace.GoalRunning {
		return true
	}
	found, ok := a.openWorkspace(dir)
	return ok && a.changeGoal(goals, found, t.Parent.ID, func(*workspace.Goal, goalView) bool { return true })
}

// goalResume lets stopped steps be tried again, each as a new task, and wakes
// those a restart paused.
func (a *App) goalResume(goals workspace.Goals, found []*workspace.Project, names []string, budget string) int {
	id, only, tokens := names[0], "", 0
	if len(names) > 1 {
		only = names[1]
	}
	if budget != "" && budget != "none" {
		var err error
		if tokens, err = goal.ParseTokens(budget); err != nil {
			a.errorf(err.Error())
			return ExitInvalid
		}
	}
	var again []string
	var paused []stepView
	var leads []leadResume
	ok := a.changeGoal(goals, found, id, func(g *workspace.Goal, v goalView) bool {
		if only != "" && g.Step(only) == nil {
			a.errorf(i18n.Sprintf("there is no step %q in this goal", only))
			return false
		}
		if budget != "" {
			if tokens > 0 && v.Used >= tokens {
				a.errorf(i18n.Sprintf("goal %s already used %s tokens; give it a budget above that", id, goal.FormatTokens(v.Used)))
				return false
			}
			g.Budget = tokens
		}
		for i := range g.Steps {
			s, sv := &g.Steps[i], v.Views[i]
			if only != "" && s.Name != only {
				continue
			}
			if s.Lead && sv.exists && (sv.State == stepStopped || sv.State == stepWorking) {
				leads = append(leads, leadResume{sv, leadBudget(g.Budget, &v, &sv)})
				if sv.State == stepStopped || budget != "" {
					continue
				}
				leads = leads[:len(leads)-1]
			}
			switch {
			case sv.State == stepPaused:
				paused = append(paused, sv)
				continue
			case sv.State == stepStopped:
			case sv.State == stepUnsure && sv.Why == "": // nobody will hear of it any more
			case only != "" && sv.State == stepDone && (sv.Merge == "" || sv.Gone): // its work isn't there
			default:
				continue
			}
			if s.Task != "" {
				s.Before = append(s.Before, s.Task)
			}
			s.Task, s.Started, s.Held, s.Done, s.Merge, s.Into, s.Merges = "", false, "", false, "", "", nil
			again = append(again, s.Name)
		}
		if len(again)+len(paused)+len(leads) == 0 && budget == "" {
			a.errorf(i18n.Sprintf("goal %s has no stopped step; see what it waits for with `moons workspace goal %s`", id, id))
			return false
		}
		return true
	})
	if !ok {
		return ExitInvalid
	}
	for _, name := range again {
		fmt.Fprintln(a.Stdout, i18n.Sprintf("step %s will be tried again, as a new task", name))
	}
	if budget != "" {
		fmt.Fprintln(a.Stdout, i18n.T("the budget was changed"))
	}
	code := ExitOK
	for _, l := range leads {
		if err := a.resumeLead(projectOf(found, l.Project), l); err != nil {
			a.errorf(termtext.Clean(l.Project + "/" + l.Task + ": " + err.Error()))
			code = ExitError
		} else if l.State == stepStopped {
			fmt.Fprintln(a.Stdout, i18n.Sprintf("step %s goes on", l.Name))
		}
	}
	for _, sv := range paused {
		ref := sv.Project + "/" + sv.Task
		p := projectOf(found, sv.Project)
		if by, is := a.inProject(p).tasksDir().Moon(sv.Task).Paused(sv.Moon); is && by.By != "restart" {
			fmt.Fprintln(a.Stdout, termtext.Clean(i18n.Sprintf("step %s stays paused: %s. Look at it, then: moons workspace tasks resume %s", sv.Name, by.Reason, ref)))
			continue
		}
		rem, err := a.openProject(p)
		if err == nil {
			err = rem.Delegator().Resume(context.Background(), sv.Task)
			rem.Close()
		}
		if err != nil {
			a.errorf(termtext.Clean(ref + ": " + err.Error()))
			code = ExitError
			continue
		}
		fmt.Fprintln(a.Stdout, i18n.Sprintf("step %s goes on", sv.Name))
	}
	return code
}

func projectOf(found []*workspace.Project, id string) *workspace.Project {
	for _, p := range found {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// goalCancel stops the steps that work and lets no other start. What already
// reported stays for the person to approve or discard.
func (a *App) goalCancel(goals workspace.Goals, found []*workspace.Project, id string) int {
	var v goalView
	if !a.changeGoal(goals, found, id, func(g *workspace.Goal, now goalView) bool {
		g.Status, v = workspace.GoalCancelled, now
		return true
	}) {
		return ExitInvalid
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("goal %s is cancelled: no other step starts", id))
	code := ExitOK
	for _, sv := range v.Views {
		ref := sv.Project + "/" + sv.Task
		switch sv.State {
		case stepWorking, stepPaused:
			rem, err := a.openProject(projectOf(found, sv.Project))
			if err == nil {
				if sv.lead {
					err = stopLead(rem, sv)
				} else {
					err = rem.Delegator().Cancel(context.Background(), sv.Task)
				}
				rem.Close()
			}
			if err != nil {
				a.errorf(termtext.Clean(i18n.Sprintf("%s wasn't cancelled: %v", ref, err)))
				code = ExitError
				continue
			}
			fmt.Fprintln(a.Stdout, i18n.Sprintf("%s (%s) is cancelled; its branch stays", sv.Name, ref))
		case stepReview:
			fmt.Fprintln(a.Stdout, i18n.Sprintf("%s (%s) had reported; you can still approve, reject or cancel it", sv.Name, ref))
		case stepUnsure:
			fmt.Fprintln(a.Stdout, i18n.Sprintf("%s (%s) may have started; look with `moons workspace tasks`", sv.Name, ref))
		}
	}
	return code
}

func goalStatus(s workspace.GoalStatus) string {
	switch s {
	case workspace.GoalDone:
		return i18n.T("done")
	case workspace.GoalCancelled:
		return i18n.T("cancelled")
	}
	return i18n.T("running")
}

func (a *App) goalShow(goals workspace.Goals, found []*workspace.Project, names []string, all, asJSON bool) int {
	var list []workspace.Goal
	code := ExitOK
	if len(names) == 1 {
		g, err := goals.Get(names[0])
		if err != nil {
			a.errorf(termtext.Clean(err.Error()))
			return ExitInvalid
		}
		list = append(list, g)
	} else {
		every, bad := goals.List()
		for _, err := range bad {
			a.errorf(termtext.Clean(err.Error()))
			code = ExitError
		}
		for _, g := range every {
			if all || g.Status == workspace.GoalRunning {
				list = append(list, g)
			}
		}
	}
	views := []goalView{}
	for _, g := range list {
		views = append(views, a.lookGoal(context.Background(), g, found, true))
	}
	if asJSON {
		if c := a.tasksJSON(views); c != ExitOK {
			return c
		}
		return code
	}
	if len(views) == 0 {
		fmt.Fprintln(a.Stdout, i18n.T("no goals"))
		return code
	}
	running := map[string]bool{}
	for i, v := range views {
		if i > 0 {
			fmt.Fprintln(a.Stdout)
		}
		a.printGoal(v)
		if v.Status == workspace.GoalRunning {
			for _, s := range v.Steps {
				running[s.Project] = true
			}
		}
	}
	for _, p := range found { // why nothing moves: a question, or nobody there
		if !running[p.ID] {
			continue
		}
		pt := a.tasksOf(p, false)
		switch {
		case pt.Problem != "":
			fmt.Fprintln(a.Stdout, p.ID+": "+i18n.Sprintf("can't be used: %s", termtext.Clean(pt.Problem)))
		case !pt.Running:
			fmt.Fprintln(a.Stdout, p.ID+": "+i18n.T("stopped; its steps wait until `moons workspace serve` runs"))
		case pt.Waiting > 0:
			a.sayWaiting(pt)
		}
	}
	return code
}

func (a *App) printGoal(v goalView) {
	fmt.Fprintln(a.Stdout, termtext.Clean(fmt.Sprintf("%s · %s · %s · %s", v.ID, v.Title, goalStatus(v.Status), goalSpent(v))))
	w := tabwriter.NewWriter(a.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, i18n.T("  STEP\tMOON\tSTATUS\t"))
	for _, s := range v.Views {
		state, more := stepText(v, s)
		fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", s.Name, termtext.Clean(s.Project+"/"+s.Moon), state, termtext.Clean(strings.ReplaceAll(more, "\n", " ")))
	}
	w.Flush()
}

// stepText is where a step stands in a word, and what to know or do next.
func stepText(v goalView, s stepView) (state, more string) {
	ref := s.Project + "/" + s.Task
	more = s.Why
	switch s.State {
	case stepWaiting:
		state = i18n.T("waiting")
		if s.ready {
			more = i18n.T("starts next")
		}
	case stepUnsure:
		state = i18n.T("unknown")
	case stepWorking:
		state, more = i18n.T("working"), ref
	case stepReview:
		state, more = i18n.T("to approve"), "moons workspace tasks show "+ref
	case stepPaused:
		state, more = i18n.T("paused"), "moons workspace goal resume "+v.ID
	case stepStopped:
		state, more = i18n.T("stopped"), s.Why+" · moons workspace goal resume "+v.ID
	case stepDone:
		state = i18n.T("done")
		if s.Merge != "" {
			more = i18n.Sprintf("merged into %s (%s)", s.Into, shortCommit(s.Merge))
		}
		if s.Gone {
			state, more = i18n.T("undone"), i18n.Sprintf("the merge of %s is no longer in %s", s.Name, s.Into)
		}
	}
	if v.Status != workspace.GoalRunning && (s.State == stepStopped || s.State == stepPaused) {
		more = s.Why
	}
	return state, more
}
