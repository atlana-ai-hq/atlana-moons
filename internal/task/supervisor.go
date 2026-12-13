package task

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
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
	Now    func() time.Time // nil uses time.Now
}

// Supervisor runs delegated tasks: one goroutine per task, around its own
// moon.Moon (US-38).
type Supervisor struct {
	cfg  Config
	mu   sync.Mutex
	runs map[string]*Run
}

// NewSupervisor returns a supervisor with no task running.
func NewSupervisor(cfg Config) *Supervisor {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Supervisor{cfg: cfg, runs: map[string]*Run{}}
}

// Template is the moon a task is an instance of.
type Template struct {
	Spec moonspec.Moon // as it is when the task starts; the task keeps it
	// Build gives the task's moon its driver and gates. cfg arrives with
	// Spec, Store, Worktree, Task, Label, Alerts and AfterTurn set; root is
	// the project folder in the task's worktree, where its scripts run.
	Build func(root string, cfg moon.Config) (moon.Config, error)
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
// a store of its own, and a moon that starts on the prompt.
func (s *Supervisor) Start(ctx context.Context, tpl Template, prompt string, parent Parent) (*Run, error) {
	spec := tpl.Spec
	t, err := New(spec.Name, prompt, parent, s.cfg.Now())
	if err != nil {
		return nil, err
	}
	tree, err := s.cfg.Trees.AddTask(ctx, spec.Name, t.ID)
	if err != nil {
		return nil, err
	}
	t.Base = tree.Base
	r := &Run{s: s, tree: tree, t: t, out: make(chan moon.Event, 256), stop: make(chan struct{})}
	undo := func(err error) (*Run, error) {
		_, _ = s.cfg.Trees.RemoveTask(context.WithoutCancel(ctx), t.ID)
		return nil, err
	}
	if err := s.cfg.Store.Save(t); err != nil {
		return undo(err)
	}
	mcfg := moon.Config{
		Spec: spec, Store: s.cfg.Store.Moon(t.ID), Now: s.cfg.Now, Task: true, Label: t.ID, Alerts: s.cfg.Alerts,
		Worktree: func(context.Context) (moon.Worktree, error) {
			return moon.Worktree{Dir: tree.Dir, Branch: tree.Branch}, nil
		},
		AfterTurn: func(_, reply string) error { return r.afterTurn(reply) },
	}
	if tpl.Build != nil {
		if mcfg, err = tpl.Build(tree.Dir, mcfg); err != nil {
			return undo(err)
		}
	}
	if r.mo, err = moon.New(mcfg); err != nil {
		return undo(err)
	}
	s.mu.Lock()
	s.runs[t.ID] = r
	s.mu.Unlock()
	go r.forward()
	if err := r.mo.Send(ctx, prompt); err != nil {
		r.note(err.Error())
	}
	return r, nil
}

// Get returns the running task id.
func (s *Supervisor) Get(id string) (*Run, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.runs[id]
	return r, ok
}

// Runs returns the tasks started in this run of the app, oldest first.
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

// Cancel ends task id: it stops its turn, commits what it changed as `wip`
// so the branch keeps it (unless a secret is in it), and keeps the branch.
func (s *Supervisor) Cancel(ctx context.Context, id string) error {
	r, ok := s.Get(id)
	if !ok {
		return &Error{CodeUnknownTask, i18n.Sprintf("no running task %s", id)}
	}
	return r.cancel(ctx)
}

// Stop stops every task's turn and goroutine, for when the app closes. Their
// status stays as it is.
func (s *Supervisor) Stop() {
	for _, r := range s.Runs() {
		r.mo.Cancel()
		r.once.Do(func() { close(r.stop) })
	}
}

// Run is one running task. It is what the TUI shows as the task's chat: its
// name is the task id.
type Run struct {
	s    *Supervisor
	mo   *moon.Moon
	tree worktree.Assignment
	out  chan moon.Event
	stop chan struct{}
	once sync.Once

	mu sync.Mutex // guards t; held through a commit
	t  Task
}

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

// Task returns a copy of the task record.
func (r *Run) Task() Task {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.t
	t.Commits = append([]string(nil), r.t.Commits...)
	return t
}

// Tree is the task's worktree.
func (r *Run) Tree() worktree.Assignment { return r.tree }

func (r *Run) created() time.Time { return r.t.CreatedAt } // never changes

// Send starts a turn in the task. An ended task takes no more turns; a
// paused one takes them again once `moons resume <id>` ends the pause.
func (r *Run) Send(ctx context.Context, text string) error {
	r.mu.Lock()
	if r.t.Ended() {
		r.mu.Unlock()
		return errors.New(i18n.Sprintf("task %s is %s; delegate a new one", r.t.ID, r.t.Status))
	}
	// `moons pause|resume <id>` change only pause.json: follow it.
	_, paused := r.s.cfg.Store.Moon(r.t.ID).Paused(r.t.Moon)
	if paused != (r.t.Status == Paused) {
		to := Paused
		if !paused {
			to = r.t.ResumeTo
		}
		if r.t.To(to, r.s.cfg.Now()) == nil {
			r.saveLocked()
		}
	}
	r.mu.Unlock()
	return r.mo.Send(ctx, text)
}

// forward passes the moon's events on until the supervisor stops.
func (r *Run) forward() {
	for {
		select {
		case <-r.stop:
			return
		case e := <-r.mo.Events():
			e.Moon = r.t.ID
			select {
			case r.out <- e:
			case <-r.stop:
				return
			}
		}
	}
}

// note shows text in the task's chat as a warning.
func (r *Run) note(text string) {
	select {
	case r.out <- moon.Event{Moon: r.t.ID, Kind: moon.EventWarning, Text: text}:
	default: // nobody reads: the chat is gone
	}
}

// afterTurn runs when a turn ends with a reply: it keeps the reply as the
// report and commits what the turn changed.
func (r *Run) afterTurn(reply string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.t.SetReport(reply)
	r.t.UpdatedAt = r.s.cfg.Now().UTC()
	err := r.commitLocked(commitMessage(r.t.ID, reply, r.t.Prompt))
	r.saveLocked()
	return err
}

// cancel stops the task, keeping its changes in a wip commit.
func (r *Run) cancel(ctx context.Context) error {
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
	err := r.commitLocked(fmt.Sprintf("task %s: wip", r.t.ID))
	if r.t.Status == Paused { // a secret: the changes stay, uncommitted
		r.t.ResumeTo = ""
	}
	_ = r.t.To(Cancelled, r.s.cfg.Now())
	r.saveLocked()
	return err
}

// commitLocked commits every change in the worktree with msg, after the
// watcher's secret check. A known secret pauses the task and commits
// nothing; a possible one only raises an alert.
func (r *Run) commitLocked(msg string) error {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	trees := r.s.cfg.Trees
	diff, err := trees.StageTask(ctx, r.tree)
	if err != nil {
		_ = trees.UnstageTask(ctx, r.tree)
		return errors.New(i18n.Sprintf("can't commit task %s: %v", r.t.ID, err))
	}
	if diff == "" {
		return nil
	}
	_, hits := watch.Scan(watch.Reply, added(diff))
	var notes []string
	for _, h := range hits {
		if h.Rule != watch.SecretLeak {
			continue
		}
		if h.Severity == watch.High {
			_ = trees.UnstageTask(ctx, r.tree)
			return r.pauseLocked(h)
		}
		notes = append(notes, r.alert(h, watch.Alerted, i18n.Sprintf("possible %s in the changes of task %s", h.What, r.t.ID)))
	}
	sha, err := trees.CommitTask(ctx, r.tree, msg)
	if err != nil {
		_ = trees.UnstageTask(ctx, r.tree)
		return errors.New(i18n.Sprintf("can't commit task %s: %v", r.t.ID, err))
	}
	r.t.Commits = append(r.t.Commits, sha)
	if len(notes) > 0 {
		return errors.New(strings.Join(notes, "\n"))
	}
	return nil
}

// pauseLocked pauses the task for a secret found in its changes.
func (r *Run) pauseLocked(h watch.Hit) error {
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
	return errors.New(i18n.Sprintf("watcher: %s. Nothing was committed and task %s is paused. Remove the key from %s and replace it: the provider may already have it. Then run `moons resume %s`", text, r.t.ID, r.tree.Dir, r.t.ID))
}

// alert saves an alert about the task and returns its note.
func (r *Run) alert(h watch.Hit, action, text string) string {
	r.alertWith(alertID(), h, action, text)
	return i18n.Sprintf("watcher: %s (%s)", text, h.Rule)
}

func (r *Run) alertWith(id string, h watch.Hit, action, text string) {
	if r.s.cfg.Alerts == "" {
		return
	}
	a := watch.Alert{TS: r.s.cfg.Now().UTC(), ID: id, Rule: h.Rule, Severity: h.Severity, Moon: r.t.ID, Summary: text, Action: action}
	if err := watch.Append(r.s.cfg.Alerts, a); err != nil {
		r.note(i18n.Sprintf("can't save the alert: %v", err))
	}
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
