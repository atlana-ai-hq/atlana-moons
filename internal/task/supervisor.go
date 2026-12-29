package task

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

// gitTimeout bounds the git commands of one commit.
const gitTimeout = 2 * time.Minute

// Config builds a Supervisor.
type Config struct {
	Store Store             // the project's state folder
	Trees *worktree.Manager // the project's worktrees
	// Alerts is the state folder the watcher's alerts go to; "" for none.
	Alerts string
	// AlertsDir, when set, is asked as each task starts, instead of Alerts:
	// a watcher added while the app runs watches the next tasks (US-45).
	AlertsDir func() string
	// OnAlert hears each alert about a task (US-45); nil for none. It must
	// not call back into the task's run.
	OnAlert func(taskID string, a watch.Alert)
	// Fix gives the fix of a watcher rule (US-36): the fixing moon's
	// template and how many fixes one task may get. ok is false when the
	// rule has none.
	Fix func(rule string) (tpl Template, limit int, ok bool, err error)
	// Approvals is the approval queue a reported task's merge waits in
	// (US-40); nil makes one that logs nothing.
	Approvals *approve.Queue
	// Dial starts `moons task-run` on a worker (US-33); nil runs no task
	// remotely.
	Dial Dialer
	Now  func() time.Time // nil uses time.Now
}

// Supervisor runs delegated tasks: one goroutine per task, around its own
// moon.Moon (US-38). It tells what happens to them on Updates (US-39).
type Supervisor struct {
	cfg     Config
	mu      sync.Mutex
	runs    map[string]*Run
	updates chan Update
	auto    atomic.Bool // merges are approved at once (US-41), from AutoApprove on
	// startMu makes counting and starting one step when a cap is set (US-49).
	startMu sync.Mutex
	fixMu   sync.Mutex // one fix decision at a time (US-36)
	// bg counts the background merges and fix starts, so a test can wait
	// for them before removing the project.
	bg sync.WaitGroup
}

// Update is a change to a task, for the TUI and attached clients.
type Update struct {
	Task    Task    // the record after the change
	Run     *Run    // the task's run: always set, except when Removed
	Report  *Report // set when a turn ended (or failed)
	Removed bool    // the task was discarded
	Pending bool    // its merge waits for /approve or /reject (US-40)
	Note    string  // what --auto-approve did, for the chat that delegated the task (US-41)
}

// Report is what a task tells the chat that delegated it when a turn ends.
type Report struct {
	Reply  string   `json:"reply,omitempty"`
	Commit string   `json:"commit,omitempty"` // the last commit of the turn, by moons or the agent; "" when it changed nothing
	Files  []string `json:"files,omitempty"`  // what the turn's commits changed
	Err    string   `json:"err,omitempty"`    // why the turn failed
	Note   string   `json:"note,omitempty"`   // why nothing was committed (a secret, git)
}

// NewSupervisor returns a supervisor with no task running.
func NewSupervisor(cfg Config) *Supervisor {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Approvals == nil {
		cfg.Approvals = approve.New("", cfg.Now)
	}
	return &Supervisor{cfg: cfg, runs: map[string]*Run{}, updates: make(chan Update, 1024)}
}

// Updates tells every change to a task. One reader takes them.
func (s *Supervisor) Updates() <-chan Update { return s.updates }

func (s *Supervisor) tell(u Update) {
	select {
	case s.updates <- u:
	default: // nobody reads: the task's record still has it
	}
}

// Template is the moon a task is an instance of.
type Template struct {
	Spec moonspec.Moon // as it is when the task starts; the task keeps it
	// Build gives the task's moon its driver and gates. cfg arrives with
	// Spec, Store, Worktree, Task, Label, Alerts and AfterTurn set; root is
	// the project folder in the task's worktree, where its scripts run.
	Build func(root string, cfg moon.Config) (moon.Config, error)
	// MaxRunning, when set, refuses the task while that many tasks are
	// working (moons.yaml tasks.max_running, US-49). Reported and paused
	// tasks don't count.
	MaxRunning int
}

// CodeTooManyTasks is the refusal when tasks.max_running are working.
const CodeTooManyTasks = "too_many_tasks"

// Working counts the tasks that are working now.
func (s *Supervisor) Working() int {
	n := 0
	for _, r := range s.Runs() {
		if r.TaskStatus() == string(Working) {
			n++
		}
	}
	return n
}

// ChangesFiles reports whether a task of spec may change files: its access
// is ask or write, and its role, if the file sets one, lets it.
func ChangesFiles(spec moonspec.Moon) bool {
	if spec.Access != provider.AccessAsk && spec.Access != provider.AccessWrite {
		return false
	}
	return !spec.RoleEnforced() || spec.EffectiveRole() == moonspec.RoleWorker
}

// Start makes a task of tpl on prompt: a new branch and worktree from HEAD,
// a store of its own with a copy of the template, and a moon that starts on
// the prompt.
func (s *Supervisor) Start(ctx context.Context, tpl Template, prompt string, parent Parent) (*Run, error) {
	unlock, err := s.capped(tpl)
	if err != nil {
		return nil, err
	}
	defer unlock()
	t, err := New(tpl.Spec.Name, prompt, parent, s.cfg.Now())
	if err != nil {
		return nil, err
	}
	return s.begin(ctx, tpl, t, nil)
}

// StartAs starts t, a working task made elsewhere with its own id: the
// task `moons task-run` runs for another machine (US-33). Its branch must
// be the task's own.
func (s *Supervisor) StartAs(ctx context.Context, tpl Template, t Task) (*Run, error) {
	if !ValidID(t.ID) || t.Branch != Branch(t.ID) || t.Status != Working {
		return nil, &Error{CodeInvalidTask, i18n.Sprintf("task %s can't start here: it needs its own branch %s and to be working", t.ID, Branch(t.ID))}
	}
	unlock, err := s.capped(tpl)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return s.begin(ctx, tpl, t, nil)
}

// capped refuses a task past tpl.MaxRunning (US-49). Call unlock once the
// task works, so counting and starting are one step.
func (s *Supervisor) capped(tpl Template) (unlock func(), err error) {
	if tpl.MaxRunning <= 0 {
		return func() {}, nil
	}
	s.startMu.Lock()
	if n := s.Working(); n >= tpl.MaxRunning {
		s.startMu.Unlock()
		return nil, &Error{CodeTooManyTasks, i18n.Sprintf("%d tasks are working, the most tasks.max_running allows; wait for one to report, or raise it in moons.yaml", n)}
	}
	return s.startMu.Unlock, nil
}

// begin gives t its worktree and starts its moon on t.Prompt. prepare, when
// set, readies the worktree first and may change t (a resolver, US-50).
func (s *Supervisor) begin(ctx context.Context, tpl Template, t Task, prepare func(worktree.Assignment, *Task) error) (*Run, error) {
	tree, err := s.cfg.Trees.AddTask(ctx, tpl.Spec.Name, t.ID)
	if err != nil {
		return nil, err
	}
	t.Base = tree.Base
	undo := func(err error) (*Run, error) {
		_ = s.cfg.Trees.DiscardTask(context.WithoutCancel(ctx), t.ID)
		_ = s.cfg.Store.Remove(t.ID)
		return nil, err
	}
	if prepare != nil {
		if err := prepare(tree, &t); err != nil {
			return undo(err)
		}
	}
	if err := s.cfg.Store.Save(t); err != nil {
		return undo(err)
	}
	if err := s.cfg.Store.SaveSpec(t.ID, tpl.Spec); err != nil {
		return undo(err)
	}
	r, err := s.launch(t, tree, tpl)
	if err != nil {
		return undo(err)
	}
	if err := r.mo.Send(ctx, t.Prompt); err != nil {
		r.note(err.Error())
	}
	return r, nil
}

// launch builds a task's moon and starts its goroutine.
func (s *Supervisor) launch(t Task, tree worktree.Assignment, tpl Template) (*Run, error) {
	r := &Run{s: s, tree: tree, t: t, out: make(chan moon.Event, 256), stop: make(chan struct{}), alerts: s.cfg.Alerts}
	if s.cfg.AlertsDir != nil {
		r.alerts = s.cfg.AlertsDir()
	}
	mcfg := moon.Config{
		Spec: tpl.Spec, Store: s.cfg.Store.Moon(t.ID), Now: s.cfg.Now, Task: true, Label: t.ID, Alerts: r.alerts, OnAlert: r.heard,
		Worktree: func(context.Context) (moon.Worktree, error) {
			if tree.Dir == "" {
				return moon.Worktree{}, errors.New(i18n.Sprintf("the worktree of task %s isn't there", t.ID))
			}
			return moon.Worktree{Dir: tree.Dir, Branch: tree.Branch}, nil
		},
		AfterTurn: func(_, reply string) error { return r.afterTurn(reply) },
	}
	var err error
	if tpl.Build != nil {
		if mcfg, err = tpl.Build(tree.Dir, mcfg); err != nil {
			return nil, err
		}
	}
	mo, err := moon.New(mcfg)
	if err != nil {
		return nil, err
	}
	r.mo = mo
	s.mu.Lock()
	s.runs[t.ID] = r
	s.mu.Unlock()
	go r.forward()
	r.mu.Lock()
	pending := r.syncApprovalLocked()
	t = r.copyLocked()
	r.mu.Unlock()
	s.tell(Update{Task: t, Run: r, Pending: pending})
	return r, nil
}

// Restore brings back the project's tasks after a restart (US-39): their
// chats come back, and a task that was working or reported comes back
// paused, since its CLI process stopped with the app. tpl gives each task's
// moon its driver and gates; its Spec is replaced by the copy the task
// kept. Approved tasks are done and stay out. It returns the tasks it
// couldn't bring back, with why.
func (s *Supervisor) Restore(ctx context.Context, tpl func(Task, moonspec.Moon) Template) map[string]error {
	failed := map[string]error{}
	for _, t := range s.cfg.Store.List() {
		if _, ok := s.Get(t.ID); ok || t.Status == Approved {
			continue
		}
		spec, err := s.cfg.Store.LoadSpec(t.ID)
		if err != nil {
			failed[t.ID] = err
			continue
		}
		now := s.cfg.Now()
		if t.Host != "" { // US-33: its task-run stopped with the app
			if !t.Ended() {
				t.Status, t.ResumeTo, t.UpdatedAt = Failed, "", now.UTC()
			}
			if err := s.cfg.Store.Save(t); err != nil {
				failed[t.ID] = err
				continue
			}
			s.launchRemote(t, spec)
			continue
		}
		tree, ok, err := s.cfg.Trees.TaskTree(ctx, t.ID)
		reported := t.Status == Reported || t.Status == Paused && t.ResumeTo == Reported
		merged := ""
		if reported && err == nil {
			merged = s.cfg.Trees.MergedAt(ctx, t.ID, t.Tip)
		}
		switch {
		case merged != "" && t.Status == Paused: // a person's or the watcher's pause stays
		case merged != "": // moons stopped between the merge and its record
			_ = t.To(Paused, now)
			_ = s.cfg.Store.Moon(t.ID).Pause(t.Moon, store.Pause{By: "restart", TS: now.UTC(),
				Reason: i18n.Sprintf("moons restarted after merging this task as %s, before recording it; /approve records that merge, nothing is merged again", shortSHA(merged))})
		case (!ok || err != nil) && !t.Ended():
			// Without its worktree the task has nowhere to work.
			t.Status, t.ResumeTo, t.UpdatedAt = Failed, "", now.UTC()
		case t.Status == Working || t.Status == Reported:
			_ = t.To(Paused, now)
			_ = s.cfg.Store.Moon(t.ID).Pause(t.Moon, store.Pause{By: "restart", Reason: i18n.T("moons restarted"), TS: now.UTC()})
		}
		if !ok {
			tree = worktree.Assignment{}
		}
		if err := s.cfg.Store.Save(t); err != nil {
			failed[t.ID] = err
			continue
		}
		p := tpl(t, spec)
		p.Spec = spec
		if _, err := s.launch(t, tree, p); err != nil {
			failed[t.ID] = err
		}
	}
	return failed
}

// Get returns the running task id.
func (s *Supervisor) Get(id string) (*Run, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.runs[id]
	return r, ok
}

// Runs returns the tasks of this run of the app, oldest first.
func (s *Supervisor) Runs() []*Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Run, 0, len(s.runs))
	for _, r := range s.runs {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b *Run) int {
		if c := a.created().Compare(b.created()); c != 0 {
			return c
		}
		return strings.Compare(a.Name(), b.Name())
	})
	return out
}

func (s *Supervisor) run(id string) (*Run, error) {
	r, ok := s.Get(id)
	if !ok {
		return nil, &Error{CodeUnknownTask, i18n.Sprintf("no running task %s", id)}
	}
	return r, nil
}

// Cancel ends task id: it stops its turn, commits what it changed as `wip`
// so the branch keeps it (unless a secret is in it), and keeps the branch.
func (s *Supervisor) Cancel(ctx context.Context, id string) error {
	r, err := s.run(id)
	if err != nil {
		return err
	}
	return r.cancel(ctx)
}

// Resume ends task id's pause: it takes turns again.
func (s *Supervisor) Resume(id string) error {
	r, err := s.run(id)
	if err != nil {
		return err
	}
	if r.remote() != nil && r.TaskStatus() == string(Failed) { // US-33: try again
		ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
		defer cancel()
		return s.retry(ctx, r)
	}
	if _, err := s.cfg.Store.Moon(id).Resume(r.t.Moon); err != nil {
		return errors.New(i18n.Sprintf("can't resume %s: %v", id, err))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.t.Status != Paused {
		return &Error{CodeInvalidTransition, i18n.Sprintf("%s isn't paused", id)}
	}
	r.syncPauseLocked()
	return nil
}

// Discard deletes a cancelled task: its worktree, its branch and its
// record with its chat.
func (s *Supervisor) Discard(ctx context.Context, id string) error {
	r, err := s.run(id)
	if err != nil {
		return err
	}
	r.mu.Lock()
	st := r.t.Status
	r.mu.Unlock()
	if st != Cancelled {
		return &Error{CodeInvalidTransition, i18n.Sprintf("task %s is %s; cancel it first with /cancel", id, st)}
	}
	if err := s.cfg.Trees.DiscardTask(ctx, id); err != nil {
		return err
	}
	r.mo.Cancel()
	r.once.Do(func() { close(r.stop) })
	s.mu.Lock()
	delete(s.runs, id)
	s.mu.Unlock()
	if err := s.cfg.Store.Remove(id); err != nil {
		return err
	}
	s.tell(Update{Task: r.Task(), Removed: true})
	return nil
}

// Approve merges reported task id into the branch checked out in the
// project folder (US-40): --no-ff, then its worktree and branch go and it
// is approved. A task that changed nothing just closes. A refused merge
// (detached HEAD, uncommitted changes) changes nothing and the approval
// still waits; a conflict is aborted and sent to the task as its next turn.
// A task paused by a restart needs no /resume first. note goes to the log.
// commit is the one the person saw reported (TaskFacts), "" when they saw
// none: if the task offers another one by now, nothing is merged.
func (s *Supervisor) Approve(ctx context.Context, id, commit, note string) (worktree.Merged, error) {
	return s.approve(ctx, id, note, approveByUser(commit, worktree.Target{}))
}

// answer is who approves a merge and what they saw.
type answer struct {
	by     approve.By
	commit *string         // nil for auto-approve, which looks at none
	into   worktree.Target // the zero value for any
}

func approveByUser(commit string, into worktree.Target) answer {
	return answer{by: approve.ByUser, commit: &commit, into: into}
}

// approve merges task id.
func (s *Supervisor) approve(ctx context.Context, id, note string, a answer) (worktree.Merged, error) {
	by := a.by
	r, ap, err := s.waiting(id)
	if err != nil {
		return worktree.Merged{}, err
	}
	r.mu.Lock()
	if err := r.readyLocked(); err != nil {
		r.mu.Unlock()
		return worktree.Merged{}, err
	}
	if a.commit != nil {
		if now, again := r.reportedAgainLocked(*a.commit); again {
			r.mu.Unlock()
			return worktree.Merged{}, &Error{CodeReportedAgain, i18n.Sprintf("task %s now offers commit %s, not the one you saw (%s); nothing was merged. Read its latest report, then approve again", id, now, shownSHA(*a.commit))}
		}
	}
	if r.t.Host != "" { // US-33: fetch what the worker pushed and check it
		if err := r.checkFetchedLocked(ctx); err != nil {
			r.mu.Unlock()
			return worktree.Merged{}, err
		}
	}
	tip := ""
	if r.t.Host == "" { // checkFetchedLocked set the branch to what was pushed
		if tip, err = r.checkCommitsLocked(ctx); err != nil {
			r.mu.Unlock()
			return worktree.Merged{}, err
		}
	}
	merged, err := s.cfg.Trees.MergeTaskInto(ctx, id, mergeMessage(r.t), tip, a.into)
	var conflict *worktree.ConflictError
	if errors.As(err, &conflict) {
		r.t.Conflicts++
		conflicts := r.t.Conflicts
		r.saveLocked()
		r.mu.Unlock()
		_, _ = s.cfg.Approvals.Answer(ap.ID, approve.Yes, by, joinNotes(note, conflict.Error()))
		// The turn outlives this call (and the merge's timeout).
		r.settleFor(settleWait)
		prompt := conflictPrompt(id, conflict) + s.conflictContext(ctx, id, conflict)
		if serr := r.Send(context.WithoutCancel(ctx), prompt); serr != nil {
			return worktree.Merged{}, serr
		}
		hint := i18n.T("the task has the conflict as its next prompt")
		if conflicts >= maxAutoConflicts { // US-50
			hint += "; " + i18n.Sprintf("once it reports, /resolve %s starts a task that resolves it in a fresh worktree", id)
		}
		return worktree.Merged{}, fmt.Errorf("%w; %s", err, hint)
	}
	if err != nil {
		r.mu.Unlock()
		return worktree.Merged{}, err
	}
	r.t.Conflicts = 0
	r.t.Merge, r.t.Into = merged.Commit, merged.Into
	_ = r.t.To(Approved, s.cfg.Now())
	if _, err := s.cfg.Approvals.Answer(ap.ID, approve.Yes, by, note); err != nil {
		merged.Note = joinNotes(merged.Note, i18n.Sprintf("the answer wasn't logged: %v", err))
	}
	r.changedLocked(nil)
	resolves := r.t.Resolves
	r.mu.Unlock()
	r.finish()
	if resolves != "" { // US-50: the resolver brought the other task in
		merged.Note = joinNotes(merged.Note, s.resolved(ctx, resolves, id))
	}
	return merged, nil
}

// AutoApprove starts answering merges at once when the approval queue is in
// auto mode (--auto-approve, US-41): the ones waiting now, from before a
// restart, and each new one. Call it once the updates have a reader. A
// refused merge keeps waiting; a conflict goes back to the task as with
// /approve; a pause the watcher or the user made is never lifted.
func (s *Supervisor) AutoApprove() {
	if !s.cfg.Approvals.Auto() || s.auto.Swap(true) {
		return
	}
	for _, a := range s.cfg.Approvals.Pending() {
		if a.Kind == approve.KindMerge {
			s.autoMerge(a.TaskID)
		}
	}
}

// shownSHA is a commit for a person, who may have seen none.
func shownSHA(sha string) string {
	if sha == "" {
		return i18n.T("none")
	}
	return shortSHA(sha)
}

// autoMerge approves task id's merge in the background, once AutoApprove
// is on, and tells the chat that delegated it what happened.
func (s *Supervisor) autoMerge(id string) {
	if !s.auto.Load() {
		return
	}
	s.bg.Go(func() {
		ap, ok := s.cfg.Approvals.ForTask(approve.KindMerge, id)
		r, running := s.Get(id)
		if !ok || !running {
			return
		}
		r.mu.Lock()
		stuck, resolver, fix := r.t.Conflicts >= maxAutoConflicts, r.t.Resolves != "", r.t.Parent.Kind == KindFix
		tip := r.t.Tip
		r.mu.Unlock()
		found, cancel := context.WithTimeout(context.Background(), gitTimeout)
		merged := s.cfg.Trees.MergedAt(found, id, tip)
		cancel()
		if merged != "" { // ecosystem US-2: a merge moons didn't record waits for a person
			s.tell(Update{Task: r.Task(), Run: r, Pending: true, Note: i18n.Sprintf("task %s was merged as %s before moons stopped; auto-approve leaves recording it to you: /approve", id, shortSHA(merged))})
			return
		}
		if fix { // US-36: a fix the watcher asked for is merged only by the user
			s.tell(Update{Task: r.Task(), Run: r, Pending: true, Note: i18n.Sprintf("task %s is a fix for a watcher alert; auto-approve leaves its merge to you: /approve or /reject", id)})
			return
		}
		if resolver { // US-50: a resolved conflict is merged only by the user
			s.tell(Update{Task: r.Task(), Run: r, Pending: true, Note: i18n.Sprintf("task %s resolves a conflict; auto-approve leaves its merge to you: /approve or /reject", id)})
			return
		}
		if stuck {
			s.tell(Update{Task: r.Task(), Run: r, Pending: true, Note: i18n.Sprintf("task %s's merge conflicted %d times in a row; auto-approve leaves it to you: /approve, /reject or /resolve", id, maxAutoConflicts)})
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
		defer cancel()
		if !r.settle(ctx) { // a conflict can start the next turn
			return
		}
		m, err := s.approve(ctx, id, "", answer{by: approve.ByAuto})
		text := i18n.Sprintf("auto-approved: %s %s", ap.Kind, ap.Summary)
		var conflict *worktree.ConflictError
		switch {
		case errors.As(err, &conflict):
			text += "\n" + err.Error()
		case err != nil:
			text += "\n" + i18n.Sprintf("not merged: %v. It waits for /approve.", err)
		case m.Commit == "":
			text += "\n" + i18n.Sprintf("task %s is approved; it changed nothing, so nothing was merged", id)
		default:
			text += "\n" + i18n.Sprintf("task %s is merged into %s (%s); its worktree and branch are removed", id, m.Into, short(m.Commit))
		}
		if m.Note != "" {
			text += "\n" + m.Note
		}
		s.tell(Update{Task: r.Task(), Run: r, Pending: r.TaskPending(), Note: text})
	})
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// reportedAgainLocked is the commit the task offers, for a person, and
// whether it is another one than they saw.
func (r *Run) reportedAgainLocked(seen string) (now string, again bool) {
	now = r.t.Offered()
	if seen == now {
		return "", false
	}
	// Whoever asked may have missed the update that says so: tell again.
	r.s.tell(Update{Task: r.copyLocked(), Run: r, Pending: true})
	return shownSHA(now), true
}

// Reject sends reported task id back to work: text is its next turn, in the
// same instance (US-40). commit is the one the person saw, as in Approve.
func (s *Supervisor) Reject(ctx context.Context, id, commit, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return &Error{CodeInvalidTask, i18n.T("say what to change: /reject <text>")}
	}
	r, ap, err := s.waiting(id)
	if err != nil {
		return err
	}
	r.mu.Lock()
	if err = r.readyLocked(); err == nil {
		if now, again := r.reportedAgainLocked(commit); again {
			err = &Error{CodeReportedAgain, i18n.Sprintf("task %s now offers commit %s, not the one you saw (%s); it wasn't sent back. Read its latest report, then reject again", id, now, shownSHA(commit))}
		}
	}
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if _, err := s.cfg.Approvals.Answer(ap.ID, approve.No, approve.ByUser, text); err != nil {
		return err
	}
	r.settleFor(settleWait)
	return r.Send(ctx, text)
}

// settleWait bounds how long an answer waits for the reporting turn to end.
const settleWait = 5 * time.Second

// settle waits for the turn that reported to end: a task reports at the
// end of its turn, a moment before its moon is idle, and an answer sent in
// between would find it busy. false when ctx ends or the task stops first.
func (r *Run) settle(ctx context.Context) bool {
	for r.mo.State() == moon.Running {
		select {
		case <-time.After(10 * time.Millisecond):
		case <-r.stop:
			return false
		case <-ctx.Done():
			return false
		}
	}
	return true
}

// settleFor is settle for at most d.
func (r *Run) settleFor(d time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	r.settle(ctx)
}

// waiting is task id and the merge approval it waits for.
func (s *Supervisor) waiting(id string) (*Run, approve.Approval, error) {
	r, err := s.run(id)
	if err != nil {
		return nil, approve.Approval{}, err
	}
	ap, ok := s.cfg.Approvals.ForTask(approve.KindMerge, id)
	if !ok {
		return nil, approve.Approval{}, &approve.Error{Code: approve.CodeGone, Message: i18n.Sprintf("nothing to approve for task %s", id)}
	}
	return r, ap, nil
}

// Stop stops every task's turn and goroutine, for when the app closes. Their
// status stays as it is.
// Close stops the supervisor for good, for when the app quits: it cancels
// every task's turn and waits, until the deadline, for what is still being
// written (a turn ending, a background merge or fix start), then stops.
// False means the deadline passed first; it stops anyway.
func (s *Supervisor) Close(deadline time.Time) bool {
	ok := true
	settle := func() {
		for _, r := range s.Runs() {
			r.mo.Cancel()
			for busy(r.mo.State()) {
				if time.Now().After(deadline) {
					ok = false
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	settle()
	done := make(chan struct{})
	go func() { s.bg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Until(deadline)):
		ok = false
	}
	settle() // a background merge may have sent a task back to work
	s.Stop()
	return ok
}

// busy is a moon state in which it may still write.
func busy(st moon.State) bool { return st == moon.Running || st == moon.WaitingApproval }

func (s *Supervisor) Stop() {
	for _, r := range s.Runs() {
		r.mo.Cancel()
		if rm := r.remote(); rm != nil {
			rm.hangUp()
		}
		r.once.Do(func() { close(r.stop) })
	}
}

// workerEnd bounds the wait for a worker to end a finished task.
const workerEnd = 10 * time.Second

// finish ends the run of a task that is done. A worker is told, in the
// background, so its task-run ends and removes its clone.
func (r *Run) finish() {
	r.mo.Cancel()
	stop := func() { r.once.Do(func() { close(r.stop) }) }
	rm := r.remote()
	if rm == nil {
		stop()
		return
	}
	r.s.bg.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), workerEnd)
		defer cancel()
		rm.end(ctx)
		stop()
	})
}

// Run is one running task. It is what the TUI shows as the task's chat: its
// name is the task id.
type Run struct {
	s    *Supervisor
	mo   actor // a *moon.Moon, or a *remoteMoon (US-33)
	tree worktree.Assignment
	out  chan moon.Event
	stop chan struct{}
	once sync.Once

	mu      sync.Mutex // guards t and overlap; held through a commit
	t       Task       // t.Conflicts: merges in a row that conflicted (US-41 stops auto-approving at maxAutoConflicts)
	overlap string     // other open tasks that change the same files (US-50)
	alerts  string     // where its alerts go; "" when nothing watches it
}

// heard passes an alert about the task on (US-45).
func (r *Run) heard(a watch.Alert) {
	if r.s.cfg.Fix != nil && a.Task != "" {
		r.s.bg.Go(func() { r.s.fixAlert(a) }) // heard may run while r.mu is held
	}
	if r.s.cfg.OnAlert != nil {
		r.s.cfg.OnAlert(a.Task, a) // a.Task, not r.t: heard may run while r.mu is held
	}
}

// maxAutoConflicts is how many conflicting merges in a row --auto-approve
// sends back to a task before it leaves the merge to the user.
const maxAutoConflicts = 2

// Name is the task id.
func (r *Run) Name() string { return r.t.ID }

// Spec is the template as it was when the task started.
func (r *Run) Spec() moonspec.Moon { return r.mo.Spec() }

// State is the state of the task's moon.
func (r *Run) State() moon.State { return r.mo.State() }

// Usage is the task's token use.
func (r *Run) Usage() provider.Usage { return r.mo.Usage() }

// Events are the moon's events, named after the task.
func (r *Run) Events() <-chan moon.Event { return r.out }

// Cancel stops the running turn; the task goes on.
func (r *Run) Cancel() { r.mo.Cancel() }

// TaskOf is the template's name.
func (r *Run) TaskOf() string { return r.t.Moon }

// TaskChat is the chat that delegated the task.
func (r *Run) TaskChat() string { return r.t.Parent.Chat }

// TaskPending reports whether the task's merge waits for an answer.
func (r *Run) TaskPending() bool {
	_, ok := r.s.cfg.Approvals.ForTask(approve.KindMerge, r.t.ID)
	return ok
}

// maxRequest is how many characters of a task's request its facts carry.
const maxRequest = 200

// TaskFacts is what the task's record says about it, for Mission Control.
func (r *Run) TaskFacts() mission.TaskFacts { return r.FactsAt(r.Task()) }

// FactsAt is TaskFacts as the record was at t, one of the task's updates.
func (r *Run) FactsAt(t Task) mission.TaskFacts {
	a, _ := r.s.cfg.Approvals.ForTask(approve.KindMerge, t.ID)
	request := strings.Join(strings.Fields(t.Prompt), " ")
	if c := []rune(request); len(c) > maxRequest {
		request = string(c[:maxRequest-1]) + "…"
	}
	return mission.TaskFacts{ParentKind: t.Parent.Kind, Parent: t.Parent.ID, Commit: t.Offered(), Approval: a.ID, Created: t.CreatedAt, Updated: t.UpdatedAt,
		Request: request, File: t.File, Files: t.Files, Unchanged: t.Base != "" && t.Offered() == t.Base}
}

// TaskStatus is the task's status.
func (r *Run) TaskStatus() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(r.t.Status)
}

// Task returns a copy of the task record.
func (r *Run) Task() Task {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.copyLocked()
}

func (r *Run) copyLocked() Task {
	t := r.t
	t.Commits = append([]string(nil), r.t.Commits...)
	t.FixedBy = slices.Clone(r.t.FixedBy)
	return t
}

// Tree is the task's worktree.
func (r *Run) Tree() worktree.Assignment { return r.tree }

func (r *Run) created() time.Time { return r.t.CreatedAt } // never changes

// Send starts a turn in the task. An ended task takes no more turns; a
// paused one takes them again once the pause ends (/resume, `moons resume
// <id>`). A reported task goes back to working.
func (r *Run) Send(ctx context.Context, text string) error {
	r.mu.Lock()
	if r.t.Ended() {
		r.mu.Unlock()
		return errors.New(i18n.Sprintf("task %s is %s; delegate a new one", r.t.ID, r.t.Status))
	}
	r.syncPauseLocked()
	if r.t.Status == Reported && strings.TrimSpace(text) != "" {
		_ = r.t.To(Working, r.s.cfg.Now())
		r.changedLocked(nil)
	}
	r.mu.Unlock()
	return r.mo.Send(ctx, text)
}

// syncPauseLocked follows pause.json, which `moons pause|resume <id>` and
// Resume change.
func (r *Run) syncPauseLocked() {
	_, paused := r.s.cfg.Store.Moon(r.t.ID).Paused(r.t.Moon)
	if paused == (r.t.Status == Paused) {
		return
	}
	to := Paused
	if !paused {
		to = r.t.ResumeTo
	}
	if r.t.To(to, r.s.cfg.Now()) == nil {
		r.changedLocked(nil)
	}
}

// changedLocked saves the record and tells the change.
func (r *Run) changedLocked(rep *Report) {
	r.saveLocked()
	pending := r.syncApprovalLocked()
	r.s.tell(Update{Task: r.copyLocked(), Run: r, Report: rep, Pending: pending})
}

// syncApprovalLocked keeps the task's merge approval in step with its
// status: it waits while the task is reported (or paused from reported).
func (r *Run) syncApprovalLocked() bool {
	q := r.s.cfg.Approvals
	if r.t.Status != Reported && (r.t.Status != Paused || r.t.ResumeTo != Reported) {
		q.Drop(r.t.ID)
		return false
	}
	summary := i18n.Sprintf("merge task %s (%s): %s", r.t.ID, r.t.Moon, firstLine(r.t.Prompt))
	if r.overlap != "" {
		summary += "\n" + r.overlap
	}
	if _, asked := q.Ask(approve.KindMerge, r.t.ID, "", summary); asked {
		r.s.autoMerge(r.t.ID)
	}
	return true
}

// readyLocked checks the task can be approved or rejected; a pause the
// restart made ends here.
func (r *Run) readyLocked() error {
	r.syncPauseLocked()
	if r.t.Status == Paused && r.t.ResumeTo == Reported {
		st := r.s.cfg.Store.Moon(r.t.ID)
		if p, _ := st.Paused(r.t.Moon); p.By == "restart" {
			if _, err := st.Resume(r.t.Moon); err != nil {
				return errors.New(i18n.Sprintf("can't resume %s: %v", r.t.ID, err))
			}
			r.syncPauseLocked()
		}
	}
	switch r.t.Status {
	case Reported:
		return nil
	case Paused:
		return &Error{CodeInvalidTransition, i18n.Sprintf("task %s is paused; /resume it first", r.t.ID)}
	}
	return &Error{CodeInvalidTransition, i18n.Sprintf("task %s is %s; only a reported task can be approved or rejected", r.t.ID, r.t.Status)}
}

// forward passes the moon's events on until the supervisor stops. A turn
// that fails fails the task.
func (r *Run) forward() {
	for {
		select {
		case <-r.stop:
			return
		case e := <-r.mo.Events():
			e.Moon = r.t.ID
			if e.Kind == moon.EventError {
				r.fail(e.Err)
			}
			select {
			case r.out <- e:
			case <-r.stop:
				return
			}
		}
	}
}

func (r *Run) fail(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.t.Status != Working {
		return
	}
	_ = r.t.To(Failed, r.s.cfg.Now())
	text := ""
	if err != nil {
		text = err.Error()
	}
	r.changedLocked(&Report{Err: text})
}

// note shows text in the task's chat as a warning.
func (r *Run) note(text string) {
	select {
	case r.out <- moon.Event{Moon: r.t.ID, Kind: moon.EventWarning, Text: text, At: r.s.cfg.Now()}:
	default: // nobody reads: the chat is gone
	}
}

// afterTurn runs when a turn ends with a reply: it keeps the reply as the
// report, commits what the turn changed, and reports to the chat that
// delegated the task.
func (r *Run) afterTurn(reply string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.t.SetReport(reply)
	r.t.UpdatedAt = r.s.cfg.Now().UTC()
	rep := &Report{Reply: r.t.Report}
	sha, files, err := r.commitLocked(commitMessage(r.t.ID, reply, r.t.Prompt))
	rep.Commit, rep.Files = sha, files
	r.countFilesLocked()
	if err != nil {
		rep.Note = err.Error()
	}
	if r.t.Status == Working {
		_ = r.t.To(Reported, r.s.cfg.Now())
	}
	if r.t.Status == Reported { // US-50: other open tasks on the same files
		ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
		r.overlap = r.overlapLocked(ctx)
		cancel()
		if r.overlap != "" {
			rep.Note = joinNotes(rep.Note, r.overlap)
		}
	}
	r.changedLocked(rep)
	return err
}

// countFilesLocked records what approving the task would bring, over all its
// turns. It only tells tasks apart in a list: when git can't say, nothing is
// recorded and the review still shows every file.
func (r *Run) countFilesLocked() {
	r.t.File, r.t.Files = "", 0
	if r.t.Tip == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	if files, err := r.s.cfg.Trees.NewFiles(ctx, r.t.Tip, r.t.Base); err == nil && len(files) > 0 {
		r.t.File, r.t.Files = files[0], len(files)
	}
}

// cancel stops the task, keeping its changes in a wip commit.
func (r *Run) cancel(ctx context.Context) error {
	if rm := r.remote(); rm != nil { // the worker commits and pushes the wip
		rm.end(ctx)
	}
	r.mo.Cancel()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if st := r.mo.State(); st != moon.Running && st != moon.WaitingApproval {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.t.Ended() {
		return &Error{CodeInvalidTransition, i18n.Sprintf("task %s is already %s", r.t.ID, r.t.Status)}
	}
	var err error
	if r.tree.Path != "" {
		_, _, err = r.commitLocked(fmt.Sprintf("task %s: wip", r.t.ID))
	}
	if r.t.Status == Paused { // a secret: the changes stay, uncommitted
		r.t.ResumeTo = ""
	}
	_ = r.t.To(Cancelled, r.s.cfg.Now())
	r.changedLocked(nil)
	return err
}

// commitLocked checks the commits the agent made itself, then commits every
// other change in the worktree with msg. Both go through the watcher's
// secret check first: a known secret pauses the task and commits nothing; a
// possible one only raises an alert. It returns the last commit and the
// files all of them changed, and moves Tip to what was checked.
func (r *Run) commitLocked(msg string) (sha string, files []string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	trees := r.s.cfg.Trees
	own, notes, err := r.ownCommitsLocked(ctx)
	if err != nil {
		return "", nil, err
	}
	if n := len(own.Commits); n > 0 {
		sha, files = own.Commits[n-1], own.Files
	}
	diff, err := trees.StageTask(ctx, r.tree)
	if err != nil {
		_ = trees.UnstageTask(ctx, r.tree)
		return sha, files, errors.New(i18n.Sprintf("can't commit task %s: %v", r.t.ID, err))
	}
	if diff != "" {
		high, more := r.secretsLocked(diff)
		if high != nil {
			_ = trees.UnstageTask(ctx, r.tree)
			return sha, files, r.pauseLocked(*high, false)
		}
		notes = append(notes, more...)
		made, err := trees.CommitTask(ctx, r.tree, msg)
		if err != nil {
			_ = trees.UnstageTask(ctx, r.tree)
			return sha, files, errors.New(i18n.Sprintf("can't commit task %s: %v", r.t.ID, err))
		}
		sha = made
		r.t.Commits = append(r.t.Commits, sha)
		r.t.Tip, _ = trees.TaskTip(ctx, r.t.ID) // "": approve checks from the start
		changed, _ := trees.FilesOf(ctx, r.tree, sha)
		for _, f := range changed {
			if !slices.Contains(files, f) {
				files = append(files, f)
			}
		}
	}
	if len(notes) > 0 {
		return sha, files, errors.New(strings.Join(notes, "\n"))
	}
	return sha, files, nil
}

// ownCommitsLocked checks what the branch gained since Tip, the last commit
// checked: commits the agent made itself. When they can't be read, nothing
// counts as checked and the next turn starts over.
func (r *Run) ownCommitsLocked(ctx context.Context) (own worktree.New, notes []string, err error) {
	trees := r.s.cfg.Trees
	tip, err := trees.TaskTip(ctx, r.t.ID)
	if err == nil {
		own, err = trees.NewCommits(ctx, tip, cmp.Or(r.t.Tip, r.t.Base))
	}
	if err != nil {
		r.t.Tip = ""
		return worktree.New{}, nil, errors.New(i18n.Sprintf("can't check the commits of task %s: %v", r.t.ID, err))
	}
	high, notes := r.secretsLocked(own.Diff)
	if high != nil { // Tip stays: the next turn checks these commits again
		return worktree.New{}, nil, r.pauseLocked(*high, true)
	}
	r.t.Tip = tip
	for _, c := range own.Commits {
		if !slices.Contains(r.t.Commits, c) {
			r.t.Commits = append(r.t.Commits, c)
		}
	}
	return own, notes, nil
}

// checkCommitsLocked is the second secret check, on every commit a merge
// would bring in, and returns the commit it checked. It also covers tasks
// that reported to a moons that didn't check the agent's own commits.
func (r *Run) checkCommitsLocked(ctx context.Context) (tip string, err error) {
	trees := r.s.cfg.Trees
	if tip = r.t.Tip; tip == "" {
		if tip, err = trees.TaskTip(ctx, r.t.ID); err != nil {
			return "", nil // no branch: MergeTask says so
		}
	}
	all, err := trees.NewCommits(ctx, tip, r.t.Base)
	if err != nil {
		return "", err
	}
	if h := highSecret(all.Diff); h != nil {
		text := i18n.Sprintf("%s in the commits of task %s", h.What, r.t.ID)
		r.alertWith(alertID(), *h, watch.Alerted, text)
		return "", &Error{CodeInvalidTransition, i18n.Sprintf("watcher: %s; nothing was merged. A later commit that removes the key isn't enough: it stays in the history. Rewrite the commits in %s and /reject the task so it reports again, or /cancel it. Replace the key", text, r.tree.Dir)}
	}
	return tip, nil
}

// highSecret is the first known secret a diff adds.
func highSecret(diff string) *watch.Hit {
	_, hits := watch.Scan(watch.Reply, added(diff))
	for _, h := range hits {
		if h.Rule == watch.SecretLeak && h.Severity == watch.High {
			return &h
		}
	}
	return nil
}

// secretsLocked looks for secrets in what diff adds: the first known one,
// or else an alert and a note for each possible one.
func (r *Run) secretsLocked(diff string) (high *watch.Hit, notes []string) {
	if high = highSecret(diff); high != nil {
		return high, nil
	}
	_, hits := watch.Scan(watch.Reply, added(diff))
	for _, h := range hits {
		if h.Rule == watch.SecretLeak {
			notes = append(notes, r.alert(h, watch.Alerted, i18n.Sprintf("possible %s in the changes of task %s", h.What, r.t.ID)))
		}
	}
	return nil, notes
}

// pauseLocked pauses the task for a secret found in its changes, or in
// commits the agent made itself (committed).
func (r *Run) pauseLocked(h watch.Hit, committed bool) error {
	text := i18n.Sprintf("%s in the changes of task %s", h.What, r.t.ID)
	now := r.s.cfg.Now().UTC()
	id := alertID()
	if err := r.s.cfg.Store.Moon(r.t.ID).Pause(r.t.Moon, store.Pause{By: "watcher", Reason: text, AlertID: id, TS: now}); err != nil {
		return errors.New(i18n.Sprintf("can't pause task %s: %v", r.t.ID, err))
	}
	if r.t.Status != Paused {
		_ = r.t.To(Paused, now)
	}
	r.alertWith(id, h, watch.Paused, text)
	if committed {
		return errors.New(i18n.Sprintf("watcher: %s, in a commit the agent made itself. Task %s is paused and nothing was merged. Removing the key in a new commit isn't enough: it stays in the history. Rewrite the commits in %s and replace the key: the provider may already have it. Then run `moons resume %s`", text, r.t.ID, r.tree.Dir, r.t.ID))
	}
	return errors.New(i18n.Sprintf("watcher: %s. Nothing was committed and task %s is paused. Remove the key from %s and replace it: the provider may already have it. Then run `moons resume %s`", text, r.t.ID, r.tree.Dir, r.t.ID))
}

// alert saves an alert about the task and returns its note.
func (r *Run) alert(h watch.Hit, action, text string) string {
	r.alertWith(alertID(), h, action, text)
	return i18n.Sprintf("watcher: %s (%s)", text, h.Rule)
}

func (r *Run) alertWith(id string, h watch.Hit, action, text string) {
	if r.alerts == "" {
		return
	}
	a := watch.Alert{TS: r.s.cfg.Now().UTC(), ID: id, Rule: h.Rule, Severity: h.Severity, Moon: r.t.ID, Task: r.t.ID, Summary: text, Action: action}
	if err := watch.Append(r.alerts, a); err != nil {
		r.note(i18n.Sprintf("can't save the alert: %v", err))
	}
	r.heard(a)
}

func alertID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "al_" + hex.EncodeToString(b[:])
}

func (r *Run) saveLocked() {
	if err := r.s.cfg.Store.Save(r.t); err != nil {
		r.note(i18n.Sprintf("can't save task %s: %v", r.t.ID, err))
	}
}

// added is the lines a diff adds, without the + marks.
func added(diff string) string {
	var b strings.Builder
	for _, l := range strings.Split(diff, "\n") {
		if strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++ ") {
			b.WriteString(l[1:])
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// commitMessage is "task <id>: <first line>": the reply's first line that
// says something, or the prompt's.
func commitMessage(id, reply, prompt string) string {
	line := firstLine(reply)
	if line == "" {
		line = firstLine(prompt)
	}
	return fmt.Sprintf("task %s: %s", id, line)
}

func mergeMessage(t Task) string {
	return fmt.Sprintf("Merge task %s (%s): %s", t.ID, t.Moon, firstLine(t.Prompt))
}

// conflictPrompt is the turn a conflicting merge sends the task.
func conflictPrompt(id string, c *worktree.ConflictError) string {
	return i18n.Sprintf("Merging this task's branch %s into %s conflicts in: %s. Nothing was merged. Merge %s into this branch (git merge %s) and resolve the conflicts. The other side is approved work: keep its changes as well as yours, so both intents survive. Drop part of it only if it truly contradicts your task, and then say in your report exactly what you dropped and why. Report again when done.",
		worktree.TaskBranch(id), c.Into, strings.Join(c.Files, ", "), c.Into, c.Into)
}

func joinNotes(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "; " + b
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#*->` "))
		if l == "" {
			continue
		}
		if r := []rune(l); len(r) > 72 {
			l = string(r[:71]) + "…"
		}
		return l
	}
	return ""
}

// afterShort is a short poll's wait.
func afterShort() <-chan time.Time { return time.After(20 * time.Millisecond) }

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}
