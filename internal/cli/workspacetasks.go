package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/workspace"
)

// inWorkspace finds the project that ref ("station/go-engineer") names, and
// what comes after the slash. A name without a project is refused, also when
// only one project could be meant.
func (a *App) inWorkspace(root, ref string) (p *workspace.Project, name string, ok bool) {
	id, name, cut := strings.Cut(ref, "/")
	if !cut || id == "" || name == "" || strings.Contains(name, "/") {
		a.errorf(i18n.Sprintf("name the project too, as in project/%s", termtext.Clean(strings.Trim(ref, "/"))))
		return nil, "", false
	}
	found, ok := a.openWorkspace(a.workspaceDir(root))
	if !ok {
		return nil, "", false
	}
	var ids []string
	for _, p := range found {
		if p.ID != id {
			ids = append(ids, p.ID)
			continue
		}
		if why := whyNot(p); why != "" {
			a.errorf(i18n.Sprintf("project %s can't be used: %s", id, termtext.Clean(why)))
			return nil, "", false
		}
		return p, name, true
	}
	a.errorf(i18n.Sprintf("there is no project %s in this workspace; it has: %s", termtext.Clean(id), strings.Join(ids, ", ")))
	return nil, "", false
}

// ofWorkspace reports whether the server that answers in p was started by a
// workspace. Only a workspace has the lock alone.
func (a *App) ofWorkspace(p *workspace.Project) bool {
	l, err := workspace.LockShared(a.Env.LogDir, p.RepositoryID)
	if l != nil {
		l.Close()
	}
	return err == workspace.ErrBusy
}

// dialWait is how long a project's server may take to answer at first.
const dialWait = 20 * time.Second

// openProject connects to p's server, and refuses one that no workspace started.
func (a *App) openProject(p *workspace.Project) (*session.Remote, error) {
	c, err := a.inProject(p).dialServer()
	if err != nil {
		return nil, i18n.Errorf("project %s isn't running; start the workspace with `moons workspace serve`", p.ID)
	}
	if !a.ofWorkspace(p) {
		c.Close()
		return nil, i18n.Errorf("the server in project %s wasn't started by a workspace; stop it, then run `moons workspace serve`", p.ID)
	}
	host, _ := os.Hostname()
	_ = c.SetDeadline(time.Now().Add(dialWait)) // a server may accept and then say nothing
	rem, err := session.Dial(c, "moons workspace", host)
	if err != nil {
		c.Close()
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return rem, nil
}

// dialProject is openProject that says what is wrong.
func (a *App) dialProject(p *workspace.Project) (*session.Remote, bool) {
	rem, err := a.openProject(p)
	if err != nil {
		a.errorf(termtext.Clean(err.Error()))
	}
	return rem, err == nil
}

// workspaceDelegate is `moons workspace delegate <project>/<moon> "<prompt>"`.
func (a *App) workspaceDelegate(args []string) int {
	flags := flag.NewFlagSet("workspace delegate", flag.ContinueOnError)
	flags.SetOutput(a.Stderr)
	root := flags.String("root", "", i18n.T("the workspace folder (default: the current one)"))
	ref, rest := splitFirst(args)
	err := flags.Parse(rest)
	prompt := strings.TrimSpace(strings.Join(flags.Args(), " "))
	if err != nil || ref == "" || prompt == "" {
		a.errorf(i18n.T("usage: moons workspace delegate <project>/<moon> \"<prompt>\" [--root dir]"))
		return ExitInvalid
	}
	p, name, ok := a.inWorkspace(*root, ref)
	if !ok {
		return ExitInvalid
	}
	rem, ok := a.dialProject(p)
	if !ok {
		return ExitError
	}
	defer rem.Close()
	// The moon's own chat, so that `moons attach` shows the report there.
	t, note, err := rem.Delegator().Delegate(context.Background(), name, prompt, name)
	if err != nil {
		a.errorf(p.ID + ": " + termtext.Clean(err.Error()))
		return ExitError
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("started %s/%s; see it with `moons workspace tasks`", p.ID, t.Name()))
	if note != "" {
		fmt.Fprintln(a.Stdout, termtext.Clean(note))
	}
	return ExitOK
}

func (a *App) workspaceTasksUsage() int {
	a.errorf(i18n.T("usage: moons workspace tasks [--all] [--json] | show <project>/<id> [--json] | approve <project>/<id> --commit <commit> [note] | reject <project>/<id> <text> | cancel|discard|resume <project>/<id>   (each takes --root dir)"))
	return ExitInvalid
}

// workspaceTasks is `moons workspace tasks …`.
func (a *App) workspaceTasks(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "show", "approve", "reject", "cancel", "discard", "resume":
			return a.workspaceTask(args[0], args[1:])
		}
	}
	flags := flag.NewFlagSet("workspace tasks", flag.ContinueOnError)
	flags.SetOutput(a.Stderr)
	root := flags.String("root", "", i18n.T("the workspace folder (default: the current one)"))
	all := flags.Bool("all", false, i18n.T("also list approved, cancelled and failed tasks"))
	asJSON := flags.Bool("json", false, i18n.T("print JSON"))
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		return a.workspaceTasksUsage()
	}
	found, ok := a.openWorkspace(a.workspaceDir(*root))
	if !ok {
		return ExitInvalid
	}
	list := []projectTasks{}
	for _, p := range found {
		list = append(list, a.tasksOf(p, *all))
	}
	if *asJSON {
		return a.tasksJSON(list)
	}
	w := tabwriter.NewWriter(a.Stdout, 0, 0, 2, ' ', 0)
	n := 0
	for _, pt := range list {
		for _, t := range pt.Tasks {
			if n++; n == 1 {
				fmt.Fprintln(w, i18n.T("TASK\tMOON\tSTATUS\tAGE"))
			}
			fmt.Fprintf(w, "%s/%s\t%s\t%s\t%s\n", pt.Project, t.ID, termtext.Clean(t.Moon), t.Status, age(a.now().Sub(t.CreatedAt)))
		}
	}
	w.Flush()
	if n == 0 {
		fmt.Fprintln(a.Stdout, i18n.T("no tasks"))
	}
	for _, pt := range list {
		switch {
		case pt.Problem != "":
			fmt.Fprintln(a.Stdout, pt.Project+": "+i18n.Sprintf("can't be used: %s", termtext.Clean(pt.Problem)))
		case !pt.Running && len(pt.Tasks) > 0:
			fmt.Fprintln(a.Stdout, pt.Project+": "+i18n.T("stopped; its tasks wait until `moons workspace serve` runs"))
		}
		if pt.Waiting > 0 {
			a.sayWaiting(pt)
		}
	}
	return ExitOK
}

// sayWaiting says that pt's moons ask something, and where to answer.
func (a *App) sayWaiting(pt projectTasks) {
	fmt.Fprintln(a.Stdout, pt.Project+": "+i18n.Sprintf("questions waiting for your answer: %d. Answer them with: moons workspace open", pt.Waiting))
}

type projectTasks struct {
	Project string `json:"project"`
	Running bool   `json:"running"` // a workspace serves it now
	Problem string `json:"problem,omitempty"`
	// Waiting is how many permissions, plans and delegations wait for an
	// answer there. A question names its moon and not always its task, so they
	// are counted for the project.
	Waiting int         `json:"waiting_questions,omitempty"`
	Tasks   []task.Task `json:"tasks"`
}

// tasksOf reads p's tasks from its own folder, and asks its server how many
// questions wait.
func (a *App) tasksOf(p *workspace.Project, all bool) projectTasks {
	pt := projectTasks{Project: p.ID, Problem: whyNot(p), Tasks: []task.Task{}}
	if pt.Problem != "" {
		return pt
	}
	there := a.inProject(p)
	if c, err := there.dialServer(); err == nil {
		pt.Running = a.ofWorkspace(p)
		if rem, err := session.Dial(c, "moons workspace", ""); err == nil {
			pt.Waiting = rem.Waiting()
			if g := rem.GoalState(); g != nil {
				pt.Waiting += len(g.Asks())
			}
			rem.Close()
		} else {
			c.Close()
		}
	}
	for _, t := range there.tasksDir().List() {
		if all || !t.Ended() {
			pt.Tasks = append(pt.Tasks, t)
		}
	}
	return pt
}

// workspaceTask is one of `moons workspace tasks show|approve|reject|cancel|
// discard|resume <project>/<id>`.
func (a *App) workspaceTask(verb string, args []string) int {
	flags := flag.NewFlagSet("workspace tasks "+verb, flag.ContinueOnError)
	flags.SetOutput(a.Stderr)
	root := flags.String("root", "", i18n.T("the workspace folder (default: the current one)"))
	commit, asJSON := new(string), new(bool)
	switch verb {
	case "approve":
		flags.StringVar(commit, "commit", "", i18n.T("the commit that `show` printed"))
	case "show":
		flags.BoolVar(asJSON, "json", false, i18n.T("print JSON"))
	}
	ref, rest := splitFirst(args)
	if err := flags.Parse(rest); err != nil || ref == "" {
		return a.workspaceTasksUsage()
	}
	text := strings.TrimSpace(strings.Join(flags.Args(), " "))
	if verb == "reject" && text == "" || verb != "reject" && verb != "approve" && text != "" {
		return a.workspaceTasksUsage()
	}
	p, id, ok := a.inWorkspace(*root, ref)
	if !ok {
		return ExitInvalid
	}
	if !task.ValidID(id) {
		a.errorf(i18n.Sprintf("invalid task id %q", id))
		return ExitInvalid
	}
	switch verb {
	case "show":
		return a.workspaceShow(p, id, *asJSON)
	case "approve":
		return a.workspaceApprove(p, id, *commit, text)
	}
	rem, ok := a.dialProject(p) // only to refuse a server that isn't the workspace's
	if !ok {
		return ExitError
	}
	rem.Close()
	if verb == "discard" && !a.keepSpent(a.workspaceDir(*root), p, id) {
		return ExitError
	}
	pass := []string{id}
	if text != "" {
		pass = append(pass, text)
	}
	return a.inProject(p).taskAction(verb, pass)
}

// shown is what `tasks show` printed about a merge. Approving needs it, so
// that a commit, a branch or a repository nobody looked at is refused.
type shown struct {
	Repository string         `json:"repository"`
	Commit     string         `json:"commit"`
	Into       mission.Target `json:"into"`
}

// shownFile is private and outside the repository.
func shownFile(p *workspace.Project, id string) string {
	return "reviews/" + p.RepositoryID + "-" + id + ".json"
}

// reviewOf asks p's server what approving task id would do.
func (a *App) reviewOf(p *workspace.Project, id string) (*mission.TaskReview, bool) {
	rem, ok := a.dialProject(p)
	if !ok {
		return nil, false
	}
	defer rem.Close()
	r, ok := rem.Delegator().(tui.Reviewer)
	if !ok {
		a.errorf(i18n.T("this server can't show reviews"))
		return nil, false
	}
	v, err := r.ReviewTask(context.Background(), mission.ReviewRequest{Task: id})
	if err != nil {
		a.errorf(p.ID + ": " + termtext.Clean(err.Error()))
		return nil, false
	}
	return &v, true
}

func (a *App) workspaceShow(p *workspace.Project, id string, asJSON bool) int {
	there := a.inProject(p)
	t, err := there.tasksDir().Load(id)
	if err != nil {
		a.errorf(p.ID + ": " + termtext.Clean(err.Error()))
		return ExitError
	}
	say := func(s string) { fmt.Fprintln(a.Stdout, termtext.Clean(s)) }
	if !asJSON {
		say(i18n.Sprintf("project: %s (%s)", p.ID, p.Dir))
		if code := there.taskShow([]string{id}); code != ExitOK {
			return code
		}
	}
	var v *mission.TaskReview
	// A restart pauses a task that had reported; its approval still waits.
	if t.Status == task.Reported || t.Status == task.Paused && t.Report != "" {
		var ok bool
		if v, ok = a.reviewOf(p, id); !ok {
			return ExitError
		}
	}
	can := v != nil && v.CanApprove() && v.Commit != ""
	if can {
		b, err := json.Marshal(shown{Repository: p.RepositoryID, Commit: v.Commit, Into: v.Into})
		if err == nil {
			err = store.ReplaceFile(a.Env.LogDir, shownFile(p, id), b)
		}
		if err != nil {
			a.errorf(err.Error())
			return ExitError
		}
	}
	if asJSON {
		return a.tasksJSON(struct {
			Project string              `json:"project"`
			Task    task.Task           `json:"task"`
			Review  *mission.TaskReview `json:"review,omitempty"`
		}{p.ID, t, v})
	}
	if v == nil {
		return ExitOK
	}
	say("")
	switch {
	case v.Merged != "":
		say(i18n.Sprintf("Already merged into %s; approving only records it.", v.Into.Branch))
	case v.Commits == 0:
		say(i18n.T("It changed nothing: approving only closes the task."))
	default:
		say(i18n.Sprintf("Approving merges %d commits, up to %s, into %s (now at %s):", v.Commits, shortCommit(v.Commit), v.Into.Branch, shortCommit(v.Into.Commit)))
	}
	for _, f := range v.Files {
		say(fmt.Sprintf("  %s %s  +%d -%d", f.Status, f.Path, f.Added, f.Deleted))
	}
	if more := v.TotalFiles - len(v.Files); more > 0 {
		say("  " + i18n.Sprintf("and %d more files", more))
	}
	if len(v.Files) > 0 {
		say(i18n.Sprintf("See every line: git -C %s diff %s...%s", shellQuote(p.Dir), shortCommit(v.Into.Commit), shortCommit(v.Commit)))
	}
	for _, f := range v.Conflicts {
		say(i18n.Sprintf("conflict: %s (approving sends it back to the task)", f))
	}
	if v.Trial == mission.TrialUnknown {
		say(i18n.T("It couldn't be checked whether the merge has conflicts."))
	}
	for _, b := range v.Blockers {
		say(i18n.Sprintf("can't be approved now: %s", b.Text))
	}
	if can {
		say("")
		say(i18n.Sprintf("Approve exactly this: moons workspace tasks approve %s/%s --commit %s", p.ID, id, shortCommit(v.Commit)))
	}
	return ExitOK
}

// shortCommit is long enough to name one commit.
func shortCommit(sha string) string { return sha[:min(12, len(sha))] }

var commitRe = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// workspaceApprove merges only what `show` printed: that commit, into that
// branch at that commit, in that repository.
func (a *App) workspaceApprove(p *workspace.Project, id, commit, note string) int {
	again := func(why string) int {
		a.errorf(why + "\n" + i18n.Sprintf("run `moons workspace tasks show %s/%s`, then approve the commit it prints", p.ID, id))
		return ExitInvalid
	}
	if commit == "" {
		return again(i18n.T("say which commit you approve, with --commit"))
	}
	if commit = strings.ToLower(commit); !commitRe.MatchString(commit) {
		return again(i18n.Sprintf("%q isn't a commit (at least 7 letters and digits)", commit))
	}
	var s shown
	b, err := os.ReadFile(filepath.Join(a.Env.LogDir, filepath.FromSlash(shownFile(p, id))))
	if err != nil || json.Unmarshal(b, &s) != nil || s.Repository != p.RepositoryID || s.Into.Commit == "" {
		return again(i18n.T("nothing was approved: this task wasn't shown yet"))
	}
	if !strings.HasPrefix(s.Commit, commit) {
		return again(i18n.T("nothing was approved: that isn't the commit that was shown last"))
	}
	rem, ok := a.dialProject(p)
	if !ok {
		return ExitError
	}
	defer rem.Close()
	r, ok := rem.Delegator().(tui.Reviewer)
	if !ok {
		a.errorf(i18n.T("this server can't show reviews"))
		return ExitError
	}
	m, err := r.ApproveInto(context.Background(), id, s.Commit, s.Into, note)
	if err != nil {
		a.errorf(p.ID + ": " + termtext.Clean(err.Error()))
		return ExitError
	}
	_ = os.Remove(filepath.Join(a.Env.LogDir, filepath.FromSlash(shownFile(p, id))))
	fmt.Fprintln(a.Stdout, p.ID+": "+termtext.Clean(approvedText(id, m)))
	return ExitOK
}
