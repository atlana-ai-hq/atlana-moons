package cli

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/gitinspect"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/ops"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/localapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/remotepr"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// CodeUnknownMoon is /delegate naming no moon.
const CodeUnknownMoon = "unknown_moon"

// tasksDir is where the project's tasks live (US-38).
func (a *App) tasksDir() task.Store {
	return task.Store{Dir: filepath.Join(a.Env.Cwd, ".moons", "state")}
}

// appTasks starts and follows delegated tasks for the TUI and `moons
// serve` (US-38, US-39).
type appTasks struct {
	a         *App
	log       *slog.Logger
	sup       *task.Supervisor
	drivers   map[string]provider.Driver
	approvals *tui.ScriptApprovals
	queue     *approve.Queue
	goals     *appGoals // steps of goals report to it (US-43); may be nil
	updates   chan tui.TaskUpdate
	pub       *remotepr.Publisher // US-35; nil without remote: {pr: true}
	flows     *appFlows           // deterministic-first US-4
	ops       taskOps             // builds manifests (deterministic-first US-6)
	quit      chan struct{}       // stops the pump
	pumped    chan struct{}       // closed when the pump has returned
	stepMu    sync.Mutex          // one StartStep at a time (US-56)
}

// newTasks starts the supervisor and brings back the project's tasks from
// the last run, paused (US-39).
func (a *App) newTasks(log *slog.Logger, drivers map[string]provider.Driver, approvals *tui.ScriptApprovals, alerts string, queue *approve.Queue, goals *appGoals) *appTasks {
	var t *appTasks
	sup := task.NewSupervisor(task.Config{Store: a.tasksDir(), Trees: a.worktrees(), Alerts: alerts, Approvals: queue,
		AlertsDir: a.watcherDir, OnAlert: goals.onAlert,
		Fix:  func(rule string) (task.Template, int, bool, error) { return t.fix(rule) },
		Dial: a.sshDial})
	t = &appTasks{a: a, log: log, sup: sup, drivers: drivers, approvals: approvals, queue: queue, goals: goals, updates: make(chan tui.TaskUpdate, 1024),
		quit: make(chan struct{}), pumped: make(chan struct{})}
	t.pub = a.publisher(queue, t.tellPR)
	if goals != nil {
		goals.tasks = t
	}
	failed := sup.Restore(context.Background(), func(tk task.Task, spec moonspec.Moon) task.Template {
		l := moonspec.Loaded{Moon: spec, Valid: true}
		var settings moonspec.Tasks
		if res, err := moonspec.Load(a.roots("")); err == nil { // the template's folder, for its scripts and MCP servers
			for _, m := range res.Moons {
				if m.Moon.Name == spec.Name {
					l.Dir, l.Source = m.Dir, m.Source
				}
			}
			settings = res.Settings.Tasks
		}
		return task.Template{Spec: spec, Build: t.build(l, settings)}
	})
	for id, err := range failed {
		log.Warn("can't restore task", "task", id, "err", err.Error())
	}
	// The restore's own updates are stale: Tasks() gives the restored ones.
	for len(sup.Updates()) > 0 {
		<-sup.Updates()
	}
	t.flows = a.newFlows(log, t, queue) // before the pump reads it
	go t.pump()
	sup.AutoApprove() // --auto-approve: what waits from the last run, then each new one
	return t
}

// stopPump stops the pump and waits for the update it is passing on.
func (t *appTasks) stopPump() {
	close(t.quit)
	<-t.pumped
}

// pump turns the supervisor's updates into the TUI's, until stopPump.
func (t *appTasks) pump() {
	defer close(t.pumped)
	for {
		var u task.Update
		select {
		case <-t.quit:
			return
		case u = <-t.sup.Updates():
		}
		if !u.Removed {
			why := ""
			if u.Report != nil {
				why = u.Report.Err
			}
			t.goals.onTask(u.Task, why, false, tokens(u.Run))
			t.flows.onTask(u.Task, why)
			t.onStreamTask(u.Task)
			t.publish(u.Task)
		}
		tu := tui.TaskUpdate{ID: u.Task.ID, Moon: u.Task.Moon, Status: string(u.Task.Status), Chat: u.Task.Parent.Chat, Removed: u.Removed, Pending: u.Pending, Note: u.Note}
		if u.Run != nil {
			tu.Task = u.Run
			tu.Facts = u.Run.FactsAt(u.Task)
		}
		if r := u.Report; r != nil {
			tu.Report = &tui.TaskReport{Reply: r.Reply, Commit: r.Commit, Files: r.Files, Err: r.Err, Note: r.Note}
		}
		select {
		case t.updates <- tu:
		default:
			t.log.Warn("task update dropped", "task", tu.ID)
		}
	}
}

// Tasks are the tasks of this run of the app.
func (t *appTasks) Tasks() []tui.Moon {
	var out []tui.Moon
	for _, r := range t.sup.Runs() {
		out = append(out, r)
	}
	return out
}

// Updates implements tui.Delegator.
func (t *appTasks) Updates() <-chan tui.TaskUpdate { return t.updates }

// Cancel implements tui.Delegator.
func (t *appTasks) Cancel(ctx context.Context, id string) error { return t.sup.Cancel(ctx, id) }

// Discard implements tui.Delegator.
func (t *appTasks) Discard(ctx context.Context, id string) error { return t.sup.Discard(ctx, id) }

// Approve implements tui.Delegator.
func (t *appTasks) Approve(ctx context.Context, id, commit, note string) (tui.TaskMerge, error) {
	m, err := t.sup.Approve(ctx, id, commit, note)
	return tui.TaskMerge{Into: m.Into, Commit: m.Commit, Note: m.Note}, err
}

// ApproveInto implements tui.Reviewer.
func (t *appTasks) ApproveInto(ctx context.Context, id, commit string, into mission.Target, note string) (tui.TaskMerge, error) {
	m, err := t.sup.ApproveInto(ctx, id, commit, into, note)
	return tui.TaskMerge{Into: m.Into, Commit: m.Commit, Note: m.Note}, err
}

// reviewTimeout bounds one review: an attached terminal waits for it.
const reviewTimeout = 45 * time.Second

// ReviewTask implements tui.Reviewer. It reads and never writes: not the
// repository, not the run history.
func (t *appTasks) ReviewTask(ctx context.Context, q mission.ReviewRequest) (mission.TaskReview, error) {
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	deps := t.a.opDeps(t.log, nil)
	if q.Page() {
		v := mission.TaskReview{Task: q.Task, Commit: q.Commit}
		if q.Commit == "" { // else pages of two reports could be read as one
			return v, i18n.New("a page of a review names its commit")
		}
		d, derr := deps.TaskDiff(ctx, q.Task, q.Commit, q.Path, q.Offset)
		if derr != nil {
			return v, &task.Error{Code: derr.Code, Message: derr.Message}
		}
		addDiff(&v, d)
		return v, nil
	}
	v, err := t.sup.Review(ctx, q.Task)
	if err != nil || v.Host != "" || v.Merged != "" || v.Commit == "" {
		return v, err
	}
	d, derr := deps.TaskDiff(ctx, q.Task, v.Commit, "", 0)
	if derr != nil { // what can't be shown can't be approved from here
		v.Blockers = append(v.Blockers, mission.Blocker{Code: derr.Code, Text: i18n.Sprintf("the changes couldn't be read: %s", derr.Message)})
	} else {
		addDiff(&v, d)
	}
	if v.Commits > 0 {
		files, err := deps.TrialMerge(ctx, v.Into.Commit, v.Commit)
		switch {
		case err != nil:
			t.log.Info("trial merge not run", "task", q.Task, "err", err.Error())
			v.Trial = mission.TrialUnknown
		case len(files) > 0:
			v.Trial, v.Conflicts = mission.TrialConflicts, files[:min(maxConflicts, len(files))]
		default:
			v.Trial = mission.TrialClean
		}
	}
	return v, nil
}

// TaskReport implements tui.Reporter.
func (t *appTasks) TaskReport(_ context.Context, q mission.ReportRequest) (mission.ReportPage, error) {
	return t.sup.Report(q)
}

// maxConflicts bounds the conflicting files a review names.
const maxConflicts = 200

func reviewFile(c gitinspect.Change) mission.ReviewFile {
	return mission.ReviewFile{Path: c.Path, Status: c.Status, Added: c.Added, Deleted: c.Deleted, Binary: c.Binary, Kind: c.Kind}
}

func reviewPatch(p *ops.Patch) *mission.ReviewPatch {
	if p == nil {
		return nil
	}
	return &mission.ReviewPatch{ReviewFile: reviewFile(p.Change), Text: p.Text, Bytes: p.Bytes, Complete: p.Complete, Redacted: p.Redacted}
}

func addDiff(v *mission.TaskReview, d ops.DiffOutput) {
	for _, c := range d.Files {
		v.Files = append(v.Files, reviewFile(c))
	}
	v.TotalFiles, v.Added, v.Deleted, v.Next, v.FiltersOff = d.TotalFiles, d.Added, d.Deleted, d.NextOffset, d.FiltersOff
	v.Patch = reviewPatch(d.Patch)
}

// Reject implements tui.Delegator.
func (t *appTasks) Reject(ctx context.Context, id, commit, text string) error {
	if err := t.sup.Reject(ctx, id, commit, text); err != nil {
		return err
	}
	if tk, err := t.a.tasksDir().Load(id); err == nil {
		r, _ := t.sup.Get(id)
		t.goals.onTask(tk, "", true, tokens(r))
	}
	return nil
}

// tokens is what a task used so far, in and out; 0 without its run.
func tokens(r *task.Run) int {
	if r == nil {
		return 0
	}
	u := r.Usage()
	return u.In + u.Out
}

// Resume implements tui.Delegator.
func (t *appTasks) Resume(_ context.Context, id string) error { return t.sup.Resume(id) }

// Delegate starts a task of the moon named name, as its file is now.
func (t *appTasks) Delegate(ctx context.Context, name, prompt, chat string) (tui.Moon, string, error) {
	return t.start(ctx, name, prompt, task.FromChat(chat))
}

// DelegateOn starts the task on a worker from moons.yaml workers: (US-33).
func (t *appTasks) DelegateOn(ctx context.Context, name, prompt, chat, host string) (tui.Moon, string, error) {
	res, err := moonspec.Load(t.a.roots(""))
	if err != nil {
		return nil, "", err
	}
	w, ok := res.Settings.Worker(host)
	if !ok {
		return nil, "", &task.Error{Code: task.CodeUnknownWorker, Message: i18n.Sprintf("there is no worker %s; add it to moons.yaml workers:", host)}
	}
	tpl, err := t.template(name)
	if err != nil {
		return nil, "", err
	}
	if tpl.Spec.Auth != "subscription" && tpl.Spec.Auth != "local" {
		return nil, "", &task.Error{Code: task.CodeInvalidTask, Message: i18n.Sprintf("%s uses an API key; a remote task runs only on the worker's own subscription CLI or a local model", name)}
	}
	run, err := t.sup.StartOn(ctx, tpl, prompt, task.FromChat(chat), w)
	if err != nil {
		return nil, "", err
	}
	return run, accessNote(tpl.Spec), nil
}

// StartStep implements tui.StepStarter (US-56).
func (t *appTasks) StartStep(ctx context.Context, id, name, prompt, goal string) (tui.Moon, string, error) {
	tpl, err := t.template(name)
	if err != nil {
		return nil, "", err
	}
	// The moon's own chat, as `moons workspace delegate` does.
	tk, err := task.New(tpl.Spec.Name, prompt, task.Parent{Kind: task.KindWorkspaceGoal, ID: goal, Chat: name}, t.a.now())
	if err != nil {
		return nil, "", err
	}
	tk.ID, tk.Branch = id, task.Branch(id)
	t.stepMu.Lock()
	defer t.stepMu.Unlock()
	if task.ValidID(id) {
		if _, err := os.Lstat(t.a.tasksDir().Path(id)); !errors.Is(err, fs.ErrNotExist) {
			return nil, "", &task.Error{Code: task.CodeInvalidTask, Message: i18n.Sprintf("task %s was already started", id)}
		}
	}
	run, err := t.sup.StartAs(ctx, tpl, tk)
	if err != nil {
		return nil, "", err
	}
	return run, accessNote(tpl.Spec), nil
}

// start starts a task of the moon named name for parent.
func (t *appTasks) start(ctx context.Context, name, prompt string, parent task.Parent) (*task.Run, string, error) {
	tpl, err := t.template(name)
	if err != nil {
		return nil, "", err
	}
	run, err := t.sup.Start(ctx, tpl, prompt, parent)
	if err != nil {
		return nil, "", err
	}
	return run, accessNote(tpl.Spec), nil
}

// Resolve implements tui.Delegator (US-50).
func (t *appTasks) Resolve(ctx context.Context, id, name string) (tui.Moon, string, error) {
	orig, err := t.a.tasksDir().Load(id)
	if err != nil {
		return nil, "", err
	}
	if name == "" {
		name = orig.Moon
	}
	tpl, err := t.template(name)
	if err != nil {
		return nil, "", err
	}
	run, err := t.sup.Resolve(ctx, id, tpl)
	if err != nil {
		return nil, "", err
	}
	return run, accessNote(tpl.Spec), nil
}

// template is the moon named name as a task's template.
func (t *appTasks) template(name string) (task.Template, error) {
	res, err := moonspec.Load(t.a.roots(""))
	if err != nil {
		return task.Template{}, err
	}
	var l moonspec.Loaded
	for _, m := range res.Moons {
		if m.Moon.Name == name {
			l = m
		}
	}
	switch {
	case l.Moon.Name == "":
		return task.Template{}, errors.New(CodeUnknownMoon + ": " + i18n.Sprintf("there is no moon named %s", name))
	case !l.Valid:
		return task.Template{}, errors.New(i18n.Sprintf("%s has an invalid moon file (run `moons validate`)", name))
	}
	return task.Template{Spec: l.Moon, Build: t.build(l, res.Settings.Tasks), MaxRunning: res.Settings.Tasks.MaxRunning}, nil
}

// fix is the fix of a watcher rule from moons.yaml `watch:` (US-36), read
// when the alert comes, so an edit applies to the next alert.
func (t *appTasks) fix(rule string) (task.Template, int, bool, error) {
	res, err := moonspec.Load(t.a.roots(""))
	if err != nil {
		return task.Template{}, 0, false, err
	}
	w, ok := res.Settings.Watch[rule]
	if !ok || w.Fix == nil {
		return task.Template{}, 0, false, nil
	}
	tpl, err := t.template(w.Fix.Moon)
	if err == nil && !moonspec.FixerOK(tpl.Spec) {
		err = errors.New(i18n.Sprintf("%s can't fix: a fix needs a worker with `access: ask` or `write` whose role may change files", w.Fix.Moon))
	}
	return tpl, w.Fix.Limit(), true, err
}

// build gives a task's moon the template's driver and gates, with its
// scripts running in the task's worktree.
func (t *appTasks) build(l moonspec.Loaded, settings moonspec.Tasks) func(string, moon.Config) (moon.Config, error) {
	return func(root string, cfg moon.Config) (moon.Config, error) {
		a := t.a
		d, ok := a.driverFor(t.drivers, l.Moon)
		if !ok {
			return cfg, errors.New(i18n.Sprintf("provider %s with auth %s isn't supported yet", l.Moon.Provider, l.Moon.Auth))
		}
		if ld, ok := d.(*localapi.Driver); ok {
			ld.Approve = a.endpointApprover(l.Moon.Name, t.approvals.Approve)
		}
		d = a.guard(a.withFallback(t.drivers, l.Moon, d, func(ld *localapi.Driver) {
			ld.Approve = a.endpointApprover(l.Moon.Name, t.approvals.Approve)
		}), a.goalCheck(cfg.Label))
		cfg.TotalBudget = settings.TaskBudget // deterministic-first US-4
		if settings.Context == moonspec.TaskContextManifest && cfg.Label != "" {
			cfg.Context = t.manifestContext(cfg.Label) // deterministic-first US-6
		}
		gate := a.scriptGate(t.log, l, t.approvals.Approve)
		gate.Runner.Root = root
		cfg.Driver, cfg.Scripts, cfg.MCP = d, gate, a.mcpGate(l, t.approvals.Approve)
		cfg.AutoAllow = autoAllow(t.queue, cfg.Label)
		return cfg, nil
	}
}

// accessNote says why a task of spec can't change files; "" when it can.
func accessNote(spec moonspec.Moon) string {
	switch {
	case task.ChangesFiles(spec):
		return ""
	case spec.Access == provider.AccessAsk || spec.Access == provider.AccessWrite:
		return i18n.Sprintf("%s is a %s, so this task only reads files and reports what it found", spec.Name, spec.RoleName())
	case spec.Access == "":
		return i18n.Sprintf("%s has no access set, so this task can't change files; set `access: ask` or `access: write` in its moon.yaml to let it", spec.Name)
	}
	return i18n.Sprintf("%s has `access: %s`, so this task only reads files and reports what it found", spec.Name, spec.Access)
}

// autoAllow answers a moon's ask prompts yes under --auto-approve (US-41)
// and logs each one as a file_change answered by auto; nil when the run
// asks the user. taskID is the task the moon is an instance of, or "".
func autoAllow(q *approve.Queue, taskID string) func(string) bool {
	if q == nil || !q.Auto() {
		return nil
	}
	return func(summary string) bool {
		return q.Record(approve.KindFileChange, taskID, "", summary, approve.Yes, approve.ByAuto, "") == nil
	}
}
