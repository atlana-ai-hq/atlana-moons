package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"strings"
	"text/tabwriter"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchestrator"
	"github.com/atlana-ai-hq/atlana-moons/internal/plan"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

func (a *App) worktrees() *worktree.Manager {
	m := &worktree.Manager{Root: a.Env.Cwd, LookPath: a.Env.LookPath, Run: a.Env.Run}
	if a.hold != nil {
		m.Guard = a.hold.Check
	}
	return m
}

// roles is `moons roles assign|distribute|done|release|status` (US-26, US-27, US-29): which worker works in
// which git worktree. A running session sees a change on the moon's next turn.
func (a *App) roles(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "assign":
			return a.rolesAssign(args[1:])
		case "release":
			return a.rolesRelease(args[1:])
		case "distribute":
			return a.rolesDistribute(args[1:])
		case "integrate": // removed in v0.4.0 (US-51)
			a.errorf(i18n.T("`roles integrate` was removed: approve the stream's task instead (/approve in the app, or moons tasks approve <id>)"))
			return ExitInvalid
		case "done":
			return a.rolesDone(args[1:])
		case "status":
			return a.rolesStatus(args[1:])
		}
	}
	a.errorf(i18n.T("usage: moons roles assign <moon> --stream <id> | distribute [--dry-run] | done <moon> | release <moon> | status [--json]"))
	return ExitInvalid
}

func (a *App) rolesAssign(args []string) int {
	fs := flag.NewFlagSet("roles assign", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	stream := fs.String("stream", "", i18n.T("the stream to work on, such as us-26-s1"))
	name, rest := splitFirst(args)
	if err := fs.Parse(rest); err != nil || name == "" || *stream == "" || fs.NArg() > 0 {
		a.errorf(i18n.T("usage: moons roles assign <moon> --stream <id>"))
		return ExitInvalid
	}
	res, ok := a.load(a.roots(""))
	if !ok {
		return ExitError
	}
	var spec *moonspec.Moon
	for _, l := range res.Moons {
		if l.Moon.Name == name {
			if !l.Valid {
				a.errorf(i18n.Sprintf("moon %s is invalid; run `moons validate` for details", name))
				return ExitInvalid
			}
			spec = &l.Moon
		}
	}
	if spec == nil {
		a.errorf(i18n.Sprintf("no moon named %s", name))
		return ExitInvalid
	}
	if !spec.RoleEnforced() || spec.EffectiveRole() != moonspec.RoleWorker {
		a.errorf(i18n.Sprintf("only a worker gets a worktree; set `role: worker` in the moon.yaml of %s", name))
		return ExitInvalid
	}
	log, closeLog := a.logger()
	defer closeLog()
	release, ok := a.shareRepository(log)
	if !ok {
		return ExitError
	}
	defer release()
	t, err := a.worktrees().Add(context.Background(), name, *stream)
	if err != nil {
		return a.worktreeError(err)
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("%s works on stream %s in %s (branch %s)", name, t.StreamID, t.Dir, t.Branch))
	return ExitOK
}

func (a *App) rolesRelease(args []string) int {
	if len(args) != 1 || args[0] == "" || args[0][0] == '-' {
		a.errorf(i18n.T("usage: moons roles release <moon>"))
		return ExitInvalid
	}
	log, closeLog := a.logger()
	defer closeLog()
	release, ok := a.shareRepository(log)
	if !ok {
		return ExitError
	}
	defer release()
	t, err := a.worktrees().Remove(context.Background(), args[0])
	if err != nil {
		return a.worktreeError(err)
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("removed the worktree of %s; its commits are on branch %s", t.Moon, t.Branch))
	return ExitOK
}

// rolesDone is `moons roles done <moon>` (US-27).
func (a *App) rolesDone(args []string) int {
	if len(args) != 1 || args[0] == "" || args[0][0] == '-' {
		a.errorf(i18n.T("usage: moons roles done <moon>"))
		return ExitInvalid
	}
	log, closeLog := a.logger()
	defer closeLog()
	release, ok := a.shareRepository(log)
	if !ok {
		return ExitError
	}
	defer release()
	t, err := a.engine().Done(context.Background(), args[0])
	if err != nil {
		return a.worktreeError(err)
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("stream %s is done; %s is free", t.StreamID, t.Moon))
	return ExitOK
}

// rolesDistribute is `moons roles distribute [--dry-run]` (US-27): it gives
// the plan's ready streams to the free workers. It starts no turn.
func (a *App) rolesDistribute(args []string) int {
	fs := flag.NewFlagSet("roles distribute", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	dry := fs.Bool("dry-run", false, i18n.T("only show who would get what"))
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		a.errorf(i18n.T("usage: moons roles distribute [--dry-run]"))
		return ExitInvalid
	}
	orchestrators, workers, ok := a.roleNames()
	if !ok {
		return ExitError
	}
	if len(orchestrators) == 0 { // any number since US-52
		a.errorf(i18n.T("a project needs a valid moon with `role: orchestrator` to distribute streams"))
		return ExitInvalid
	}
	p, err := a.plan()
	if err == nil && p == nil {
		err = &plan.Error{Message: i18n.T("no plan found; point .atlana/plan at its folder")}
	}
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	if !*dry {
		// US-47: streams start as tasks, in the running app.
		return a.distributeServe(p, workers)
	}
	e := a.engine()
	jobs, given, err := e.Distribute(context.Background(), p, workers, true)
	if err != nil {
		return a.worktreeError(err)
	}
	fmt.Fprint(a.Stdout, distributeText(jobs, given, true))
	return ExitOK
}

// distributeText says what Distribute started, or would start with dry set,
// and why the other streams wait.
func distributeText(jobs, given []orchestrator.Job, dry bool) string {
	var b strings.Builder
	for _, j := range given {
		if dry {
			fmt.Fprintln(&b, i18n.Sprintf("%s would get stream %s: %s", j.Worker, j.ID, j.Title))
		} else {
			fmt.Fprintln(&b, i18n.Sprintf("%s started on stream %s: %s (task %s, branch %s)", j.Worker, j.ID, j.Title, j.Task, j.Branch))
		}
	}
	b.WriteString(pendingText(jobs))
	if len(given) == 0 {
		fmt.Fprintln(&b, i18n.T("nothing was assigned"))
	} else if !dry {
		fmt.Fprintln(&b, i18n.T("each stream's task runs now; /approve merges it when it reports, and the streams that wait for it become ready"))
	}
	return b.String()
}

// pending explains the streams nobody works on.
func (a *App) pending(jobs []orchestrator.Job) { fmt.Fprint(a.Stdout, pendingText(jobs)) }

func pendingText(jobs []orchestrator.Job) string {
	var b strings.Builder
	for _, j := range jobs {
		switch j.Status {
		case orchestrator.Queued:
			if j.Reason == task.CodeTooManyTasks {
				fmt.Fprintln(&b, i18n.Sprintf("stream %s is ready and waits for a working task to report (tasks.max_running)", j.ID))
			} else {
				fmt.Fprintln(&b, i18n.Sprintf("stream %s is ready and waits for a free worker (no_free_worker)", j.ID))
			}
		case orchestrator.Waiting:
			fmt.Fprintln(&b, i18n.Sprintf("stream %s waits for %s", j.ID, strings.Join(j.WaitsFor, ", ")))
		case orchestrator.Blocked:
			fmt.Fprintln(&b, i18n.Sprintf("stream %s is blocked: moons can't read its dependency: %s", j.ID, j.Reason))
		}
	}
	return b.String()
}

func (a *App) engine() *orchestrator.Engine {
	// Every command sees the streams' tasks (US-47), not only queue.json,
	// which the app writes a moment after an approval.
	return &orchestrator.Engine{Root: a.Env.Cwd, Trees: a.worktrees(), Tasks: a.tasksDir().List}
}

// plan loads the project's plan; nil when it has none.
func (a *App) plan() (*plan.Plan, error) {
	dir := plan.Find(a.Env.Cwd, a.Env.Getenv)
	if dir == "" {
		return nil, nil
	}
	return plan.Load(dir)
}

// brief is what the plan says about a stream, for its worker's prompt; "" when
// the plan doesn't have it.
func (a *App) brief(log *slog.Logger, stream string) string {
	p, err := a.plan()
	if err == nil && p != nil {
		if s, ok := p.Stream(stream); ok {
			var b string
			if b, err = p.Brief(s); err == nil {
				return b
			}
		}
	}
	if err != nil {
		log.Warn("plan", "stream", stream, "err", err.Error())
	}
	return ""
}

// roleNames returns the valid moons that set the role, by role.
func (a *App) roleNames() (orchestrators, workers []string, ok bool) {
	res, ok := a.load(a.roots(""))
	if !ok {
		return nil, nil, false
	}
	o, w := roleSplit(res)
	return o, w, true
}

// roleNamesErr is roleNames for the running app, which has no stderr.
func (a *App) roleNamesErr() (orchestrators, workers []string, err error) {
	res, err := moonspec.Load(a.roots(""))
	if err != nil {
		return nil, nil, err
	}
	o, w := roleSplit(res)
	return o, w, nil
}

func roleSplit(res *moonspec.Result) (orchestrators, workers []string) {
	for _, l := range res.Moons {
		if !l.Valid || !l.Moon.RoleEnforced() {
			continue
		}
		switch l.Moon.EffectiveRole() {
		case moonspec.RoleOrchestrator:
			orchestrators = append(orchestrators, l.Moon.Name)
		case moonspec.RoleWorker:
			workers = append(workers, l.Moon.Name)
		}
	}
	return orchestrators, workers
}

// rolesStatus is `moons roles status [--json]`: the streams that aren't done
// and who works on them.
func (a *App) rolesStatus(args []string) int {
	fs := flag.NewFlagSet("roles status", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	asJSON := fs.Bool("json", false, i18n.T("print JSON"))
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		a.errorf(i18n.T("usage: moons roles status [--json]"))
		return ExitInvalid
	}
	orchestrators, _, ok := a.roleNames()
	if !ok {
		return ExitError
	}
	res, ok := a.load(a.roots(""))
	if !ok {
		return ExitError
	}
	paused, alerts, aerr := a.watched(res.Moons)
	p, perr := a.plan() // a broken plan must not hide the worktrees
	jobs, err := a.engine().Jobs(p)
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	type row struct {
		orchestrator.Job
		Error string `json:"error,omitempty"`
	}
	rows, done := []row{}, 0
	for _, j := range jobs {
		if j.Status == orchestrator.Done {
			done++
			continue
		}
		r := row{Job: j}
		if j.Worker != "" {
			if _, _, err := a.worktrees().Active(context.Background(), j.Worker); err != nil {
				r.Error = err.Error()
			}
		}
		rows = append(rows, r)
	}
	code := ExitOK
	for _, err := range []error{perr, aerr} {
		if err != nil {
			a.errorf(err.Error())
			code = ExitError
		}
	}
	if *asJSON {
		name := ""
		if len(orchestrators) == 1 {
			name = orchestrators[0]
		}
		a.printJSON(map[string]any{"orchestrator": name, "jobs": rows, "done": done, "paused": paused, "alerts": alerts})
		return code
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Stdout, i18n.T("no worker has a worktree; give one with `moons roles assign <moon> --stream <id>`"))
	} else {
		tw := tabwriter.NewWriter(a.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, i18n.T("STREAM\tSTATUS\tWORKER\tBRANCH\tWORKTREE"))
		for _, r := range rows {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.ID, i18n.T(string(r.Status)), dash(r.Worker), dash(r.Branch), dash(r.Path))
		}
		tw.Flush()
		a.pending(jobs)
	}
	if done > 0 {
		fmt.Fprintln(a.Stdout, i18n.Sprintf("%d stream(s) done", done))
	}
	a.printWatched(paused, alerts)
	for _, r := range rows {
		if r.Error != "" {
			a.errorf(r.Error)
		}
	}
	return code
}

func (a *App) worktreeError(err error) int {
	a.errorf(err.Error())
	var e *worktree.Error
	if errors.As(err, &e) && e.Code == worktree.CodeConflict {
		return ExitInvalid
	}
	return ExitError
}
