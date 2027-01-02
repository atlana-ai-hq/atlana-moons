package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/workspace"
)

// How often `moons workspace serve` looks at its goals, and how long it waits
// for a command that is changing them.
const (
	goalsEvery = time.Second
	goalsWait  = 30 * time.Second
)

// Where a step stands. It is never stored: lookGoal reads it each time.
const (
	stepWaiting = "waiting" // for other steps, a tag, the budget or a free place
	stepUnsure  = "unsure"  // moons stopped while asking for it
	stepWorking = "working"
	stepReview  = "review" // its merge waits for the person
	stepPaused  = "paused"
	stepDone    = "done"
	stepStopped = "stopped" // it waits for `goal resume`
)

// stepView is a step as it stands now.
type stepView struct {
	Name    string `json:"name"`
	Project string `json:"project"`
	Moon    string `json:"moon"`
	State   string `json:"state"`
	Why     string `json:"why,omitempty"`
	Task    string `json:"task,omitempty"`
	Into    string `json:"into,omitempty"`  // the branch its work is in
	Merge   string `json:"merge,omitempty"` // and the merge commit
	// Gone says that the branch no longer has the merge.
	Gone bool `json:"merge_gone,omitempty"`
	// Merges are all merges of a step that an orchestrator does, and Tasks its
	// tasks.
	Merges []workspace.GoalMerge `json:"merges,omitempty"`
	Tasks  []string              `json:"tasks,omitempty"`
	lead   bool
	exists bool   // the project knows its task or goal
	report string // what it says it did
	paused []string
	spent  map[string]int
	ready  bool // it waits for nothing
}

// goalView is a goal as it stands now.
type goalView struct {
	workspace.Goal
	Used  int        `json:"used_tokens"`
	Views []stepView `json:"state"`
	// unmeasured is a task that reported and whose tokens aren't known.
	unmeasured string
}

func (v *goalView) step(name string) *stepView {
	for i := range v.Views {
		if v.Views[i].Name == name {
			return &v.Views[i]
		}
	}
	return nil
}

// lookGoal reads where g stands from its tasks and their repositories. It
// changes nothing. all also checks the merges that no step waits for.
func (a *App) lookGoal(ctx context.Context, g workspace.Goal, found []*workspace.Project, all bool) goalView {
	projects := map[string]*workspace.Project{}
	for _, p := range found {
		if p.OK() && g.Repositories[p.ID] == p.RepositoryID {
			projects[p.ID] = p
		}
	}
	v := goalView{Goal: g}
	v.Spent = map[string]int{}
	for id, n := range g.Spent {
		v.Spent[id] = n
	}
	needed := map[string]bool{}
	for _, s := range g.Steps {
		for _, n := range s.Needs {
			needed[n.Step] = needed[n.Step] || s.Task == ""
		}
	}
	for _, s := range g.Steps {
		p := projects[s.Project]
		sv := a.lookStep(s, p)
		if p != nil {
			for id, n := range sv.spent { // as the project's goal counted it
				v.Spent[id] = max(v.Spent[id], n)
			}
			for _, id := range append(append([]string{s.Task}, s.Before...), sv.Tasks...) {
				if !task.ValidID(id) {
					continue
				}
				n, known := a.taskTokens(p, id)
				v.Spent[id] = max(v.Spent[id], n)
				if !known && v.Spent[id] == 0 {
					v.unmeasured = s.Project + "/" + id
				}
			}
			if sv.State == stepDone && sv.Merge != "" && (all || needed[s.Name]) {
				for _, m := range sv.all() {
					in, err := inBranch(ctx, p, m.Into, m.Commit)
					sv.Gone = sv.Gone || err == nil && !in
				}
			}
		}
		v.Views = append(v.Views, sv)
	}
	v.Used = v.Goal.Used()
	for i, s := range g.Steps {
		sv := &v.Views[i]
		if sv.State != stepWaiting || sv.Why != "" {
			continue
		}
		var why []string
		for _, n := range s.Needs {
			if w := a.unmet(ctx, n, v.step(n.Step), projects, s.Project); w != "" {
				why = append(why, w)
			}
		}
		switch {
		case len(why) > 0:
			sv.Why = strings.Join(why, "; ")
		case g.Status == workspace.GoalCancelled:
			sv.Why = i18n.T("the goal was cancelled")
		case g.Budget > 0 && v.Used >= g.Budget:
			sv.Why = i18n.T("the goal used its budget")
		case g.Budget > 0 && v.unmeasured != "":
			sv.Why = i18n.Sprintf("it isn't known how many tokens %s used, so the budget can't be kept", v.unmeasured)
		default:
			sv.ready = true
		}
	}
	return v
}

// lookStep reads where s stands from its task in p; nil is a project that
// can't be used now.
func (a *App) lookStep(s workspace.GoalStep, p *workspace.Project) stepView {
	v := stepView{Name: s.Name, Project: s.Project, Moon: s.Moon, Task: s.Task, State: stepWaiting}
	if p == nil {
		v.Why = i18n.Sprintf("project %s can't be used now, or its folder has another repository", s.Project)
		if s.Task != "" {
			v.State = stepUnsure
		}
		return v
	}
	if s.Task == "" {
		if s.Held != "" {
			v.State, v.Why = stepStopped, s.Held
		}
		return v
	}
	if s.Lead {
		return a.lookLead(s, p, v)
	}
	t, err := a.inProject(p).tasksDir().Load(s.Task)
	if err != nil {
		switch {
		case !errors.Is(err, fs.ErrNotExist) && !task.IsCode(err, task.CodeUnknownTask):
			v.State, v.Why = stepUnsure, err.Error()
		case s.Done:
			v.State, v.Merge, v.Into = stepDone, s.Merge, s.Into
		case s.Started:
			v.State, v.Why = stepStopped, i18n.T("its task was discarded")
		case s.Held != "":
			v.State, v.Why = stepStopped, s.Held
		default:
			v.State = stepUnsure
		}
		return v
	}
	v.exists, v.report = true, t.Report
	switch t.Status {
	case task.Working:
		v.State = stepWorking
	case task.Reported:
		v.State = stepReview
	case task.Paused:
		if v.State = stepPaused; t.ResumeTo == task.Reported {
			v.State = stepReview // approving lifts the pause of a restart
		}
	case task.Approved:
		v.State, v.Merge, v.Into = stepDone, t.Merge, t.Into
		if t.ResolvedBy != "" { // its work came in with the resolver's merge
			if r, err := a.inProject(p).tasksDir().Load(t.ResolvedBy); err == nil {
				v.Merge, v.Into = r.Merge, r.Into
			}
		}
		if v.Merge == "" {
			v.Why = i18n.T("it changed nothing, so there is no merge")
		}
	case task.Cancelled:
		v.State, v.Why = stepStopped, i18n.T("its task was cancelled")
	default:
		v.State, v.Why = stepStopped, i18n.T("its task failed")
	}
	return v
}

// unmet says why need n of a step in project isn't there yet; "" when it is.
// Only a merge counts, never what a report says.
func (a *App) unmet(ctx context.Context, n moonspec.GoalNeed, dep *stepView, projects map[string]*workspace.Project, project string) string {
	switch {
	case dep == nil || dep.State != stepDone:
		return i18n.Sprintf("%s isn't merged yet", n.Step)
	case dep.Merge == "":
		return i18n.Sprintf("%s was approved, but it changed nothing", n.Step)
	}
	p := projects[dep.Project]
	if p == nil {
		return i18n.Sprintf("project %s can't be used now, or its folder has another repository", dep.Project)
	}
	head := ""
	if dep.Project == project { // its worktree starts from what is checked out
		st, err := p.Git().State(ctx)
		if err != nil {
			return err.Error()
		}
		head = st.Head
	}
	for _, m := range dep.all() {
		in, err := inBranch(ctx, p, m.Into, m.Commit)
		if err != nil {
			return err.Error()
		}
		if !in {
			return i18n.Sprintf("the merge of %s is no longer in %s", n.Step, m.Into)
		}
		if head == "" {
			continue
		}
		if in, err := p.Git().Contains(ctx, head, m.Commit); err != nil || !in {
			return i18n.Sprintf("the branch checked out in %s doesn't have the merge of %s", project, n.Step)
		}
	}
	if n.Tag == "" {
		return ""
	}
	tip, err := p.Git().Tag(ctx, n.Tag)
	if err != nil {
		return i18n.Sprintf("there is no tag %s in %s here; if it is published, run: git -C %s fetch --tags", n.Tag, dep.Project, shellQuote(p.Dir))
	}
	for _, m := range dep.all() {
		if in, err := p.Git().Contains(ctx, tip, m.Commit); err != nil || !in {
			return i18n.Sprintf("tag %s in %s doesn't have the merge of %s", n.Tag, dep.Project, n.Step)
		}
	}
	return ""
}

// inBranch reports whether branch still has commit merge.
func inBranch(ctx context.Context, p *workspace.Project, branch, merge string) (bool, error) {
	tip, err := p.Git().Commit(ctx, branch)
	if err != nil {
		if _, serr := p.Git().State(ctx); serr == nil { // the branch is gone, not the repository
			return false, nil
		}
		return false, err
	}
	return p.Git().Contains(ctx, tip, merge)
}

// taskTokens is what task id used so far, with moons' own estimate when its
// provider gave no count. known is false when that can't be read.
func (a *App) taskTokens(p *workspace.Project, id string) (n int, known bool) {
	dir := a.inProject(p).tasksDir()
	t, err := dir.Load(id)
	if err != nil {
		return 0, true // not started, or discarded: what it used is in Spent
	}
	st, err := dir.Moon(id).LoadState(t.Moon)
	n = st.TokensIn + st.TokensOut
	return n, err == nil && (n > 0 || t.Status == task.Working || t.Status == task.Paused && t.Report == "")
}

// stepPrompt is what the step's moon gets: its prompt, and what the steps it
// waited for did. Their reports are marked as information, and cut to fit.
func stepPrompt(g *workspace.Goal, s *workspace.GoalStep, v *goalView) string {
	if len(s.Needs) == 0 {
		return s.Prompt
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n---\nmoons: this is step %s of a goal across several repositories. Work only in this one. What the step waited for is merged in its own repository:\n", s.Prompt, s.Name)
	room := (task.MaxPrompt - len(s.Prompt) - 1024*(len(s.Needs)+1)) / len(s.Needs)
	for _, n := range s.Needs {
		dep := v.step(n.Step)
		fmt.Fprintf(&b, "\nStep %s, in project %s: commit %s, in branch %s", n.Step, dep.Project, dep.Merge, strings.ToValidUTF8(dep.Into, ""))
		if n.Tag != "" {
			fmt.Fprintf(&b, ", released as tag %s", n.Tag)
		}
		report := dep.report
		if len(report) > room {
			report = strings.ToValidUTF8(report[:max(0, room)], "") + "\n[cut]"
		}
		b.WriteString(".\n" + goal.Untrusted(report))
	}
	return b.String()
}

// driveGoals starts the steps that are ready, until ctx ends. Two workspaces
// that serve parts of the same file take turns (Goals.Lock).
func (a *App) driveGoals(ctx context.Context, dir string, found []*workspace.Project, say func(string)) {
	told := map[string]string{}
	tell := func(key, text string) { // once, until it changes
		if told[key] != text {
			if told[key] = text; text != "" {
				say(text)
			}
		}
	}
	goals := workspace.GoalsOf(a.Env.LogDir, dir)
	for {
		list, bad := goals.List()
		for _, err := range bad {
			tell(err.Error(), err.Error())
		}
		for _, g := range list {
			if g.Status == workspace.GoalRunning {
				if err := a.driveGoal(ctx, goals, g.ID, found, tell); err != nil && ctx.Err() == nil {
					tell(g.ID, i18n.Sprintf("goal %s: %v", g.ID, err))
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(goalsEvery):
		}
	}
}

// driveGoal moves goal id on. It holds the goals' lock from the look to the
// last start, so a cancel never falls between them.
func (a *App) driveGoal(ctx context.Context, goals workspace.Goals, id string, found []*workspace.Project, tell func(key, text string)) error {
	wait, cancel := context.WithTimeout(ctx, goalsWait)
	defer cancel()
	lock, err := goals.Lock(wait)
	if err != nil {
		return err
	}
	defer lock.Close()
	g, err := goals.Get(id)
	if err != nil || g.Status != workspace.GoalRunning {
		return err
	}
	save := func() error {
		if err := lock.Check(); err != nil {
			return err
		}
		g.UpdatedAt = a.now().UTC()
		return goals.Save(g)
	}
	v := a.lookGoal(ctx, g, found, false)
	if ctx.Err() != nil { // what Git didn't get to answer says nothing
		return ctx.Err()
	}
	changed := len(v.Spent) != len(g.Spent)
	for t, n := range v.Spent {
		changed = changed || g.Spent[t] != n
	}
	g.Spent = v.Spent
	done := 0
	for i := range g.Steps {
		s, sv := &g.Steps[i], &v.Views[i]
		if sv.State == stepDone && !sv.Gone {
			done++
		}
		if sv.exists && (!s.Started || s.Held != "") { // it did start
			s.Started, s.Held, changed = true, "", true
		}
		if len(sv.Merges) > len(s.Merges) {
			s.Merges, changed = sv.Merges, true
		}
		if sv.State == stepDone && !s.Done {
			s.Done, s.Merge, s.Into, changed = true, sv.Merge, sv.Into, true
		}
		if sv.State == stepUnsure && sv.Why == "" && s.Held == "" {
			s.Held, changed = i18n.T("moons stopped while it asked for this step, and can't tell whether it started"), true
			sv.State, sv.Why = stepStopped, s.Held
		}
		if sv.State == stepStopped {
			tell(id+s.Name, i18n.Sprintf("goal %s: step %s stopped: %s. When it may go on: moons workspace goal resume %s", id, s.Name, sv.Why, id))
		} else if sv.State != stepWaiting {
			tell(id+s.Name, "")
		}
	}
	if done == len(g.Steps) {
		g.Status, changed = workspace.GoalDone, true
		tell(id, i18n.Sprintf("goal %s is done: all %d steps are approved", id, len(g.Steps)))
	}
	if changed {
		if err := save(); err != nil {
			return err
		}
	}
	for i := range g.Steps {
		if v.Views[i].ready && ctx.Err() == nil {
			if err := a.startStep(ctx, &g, &v, i, found, save, tell); err != nil {
				return err
			}
		}
	}
	return nil
}

// startStep asks the step's project to start it. The task's ID is saved first:
// if moons dies before the answer, the step is never asked for again by itself.
func (a *App) startStep(ctx context.Context, g *workspace.Goal, v *goalView, i int, found []*workspace.Project, save func() error, tell func(key, text string)) error {
	s := &g.Steps[i]
	var p *workspace.Project
	for _, f := range found {
		if f.ID == s.Project {
			p = f
		}
	}
	rem, err := a.openProject(p)
	if err != nil { // nothing was asked for
		tell(g.ID+s.Name, i18n.Sprintf("goal %s: step %s waits: %v", g.ID, s.Name, err))
		return nil
	}
	defer rem.Close()
	id := task.NewID()
	start := func() (string, error) {
		st, ok := rem.Delegator().(tui.StepStarter)
		if !ok {
			return "", errOldServer()
		}
		_, note, err := st.StartStep(ctx, id, s.Moon, stepPrompt(g, s, v), g.ID)
		return note, err
	}
	if s.Lead {
		id = goal.NewID()
		start = func() (string, error) {
			st, ok := rem.GoalState().(tui.GoalStepper)
			if !ok {
				return "", errOldServer()
			}
			return "", st.StartGoal(id, s.Moon, stepPrompt(g, s, v), g.ID, leadBudget(g.Budget, v, nil))
		}
	}
	s.Task, s.Started = id, false
	if err := save(); err != nil {
		return err
	}
	note, err := start()
	switch {
	case err == nil:
		s.Started = true
		text := i18n.Sprintf("goal %s: step %s started as %s/%s", g.ID, s.Name, s.Project, s.Task)
		if note != "" {
			text += "\n" + note
		}
		tell(g.ID+s.Name, text)
	case !session.Refused(err) && !errors.Is(err, errNoSteps): // the next look finds out
		tell(g.ID+s.Name, i18n.Sprintf("goal %s: step %s: %v", g.ID, s.Name, err))
		return nil
	case strings.HasPrefix(err.Error(), task.CodeTooManyTasks+":"):
		s.Task = ""
		tell(g.ID+s.Name, i18n.Sprintf("goal %s: step %s waits: %v", g.ID, s.Name, err))
	default:
		s.Task, s.Held = "", termtext.Clean(err.Error())
	}
	return save()
}
