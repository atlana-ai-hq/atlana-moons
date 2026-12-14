package task

// US-33: a task that runs on another machine. The supervisor makes the
// task as usual but no worktree: it starts `moons task-run` on the worker
// over ssh, sends the task spec, and turns the events into the task's
// updates. The approval, the second secret check and the merge stay here.

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/remote"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// Remote task errors.
const (
	CodeUnknownWorker = "unknown_worker"
	CodeNoDialer      = "remote_refused"
)

// Pipe is a running `moons task-run` on a worker: its stdin and stdout.
type Pipe struct {
	In  io.WriteCloser
	Out io.Reader
	// Close ends the connection (kills ssh); it may be called twice.
	Close func()
}

// Dialer starts `moons task-run` on host, as `ssh -T -o BatchMode=yes
// <host> moons task-run`. It must not take ctx's end as the connection's:
// the task outlives the request that started it.
type Dialer func(ctx context.Context, host string) (*Pipe, error)

// actor is what a Run drives: a local moon, or a moon on a worker.
type actor interface {
	Spec() moonspec.Moon
	Events() <-chan moon.Event
	State() moon.State
	Usage() provider.Usage
	Send(ctx context.Context, text string) error
	Cancel()
}

// StartOn makes a task of tpl on prompt that runs on worker w: its base is
// HEAD, which must be on w.Repo already.
func (s *Supervisor) StartOn(ctx context.Context, tpl Template, prompt string, parent Parent, w moonspec.Worker) (*Run, error) {
	if s.cfg.Dial == nil {
		return nil, &Error{CodeNoDialer, i18n.T("remote workers aren't available in this session")}
	}
	if !moonspec.ValidWorkerName(w.Host) || !moonspec.ValidWorkerName(w.Repo) {
		return nil, &Error{CodeUnknownWorker, i18n.Sprintf("invalid worker %q", w.Host)}
	}
	unlock, err := s.capped(tpl)
	if err != nil {
		return nil, err
	}
	defer unlock()
	t, err := New(tpl.Spec.Name, prompt, parent, s.cfg.Now())
	if err != nil {
		return nil, err
	}
	trees := s.cfg.Trees
	if t.Base, err = trees.Head(ctx); err != nil {
		return nil, err
	}
	if err := trees.CheckPushed(ctx, t.Base, w.Repo); err != nil {
		return nil, err
	}
	t.Host, t.Repo = w.Host, w.Repo
	if err := s.cfg.Store.Save(t); err != nil {
		return nil, err
	}
	if err := s.cfg.Store.SaveSpec(t.ID, tpl.Spec); err != nil {
		_ = s.cfg.Store.Remove(t.ID)
		return nil, err
	}
	r := s.launchRemote(t, tpl.Spec)
	if err := r.remote().connect(ctx, t.Base, ""); err != nil {
		r.fail(err)
		return r, err
	}
	return r, nil
}

// launchRemote registers a remote task's run; nothing is connected yet.
func (s *Supervisor) launchRemote(t Task, spec moonspec.Moon) *Run {
	r := &Run{s: s, t: t, out: make(chan moon.Event, 256), stop: make(chan struct{}), alerts: s.cfg.Alerts}
	if s.cfg.AlertsDir != nil {
		r.alerts = s.cfg.AlertsDir()
	}
	r.mo = &remoteMoon{r: r, spec: spec, events: make(chan moon.Event, 256), state: moon.Idle}
	s.mu.Lock()
	s.runs[t.ID] = r
	s.mu.Unlock()
	go r.forward()
	r.mu.Lock()
	pending := r.syncApprovalLocked()
	t = r.copyLocked()
	r.mu.Unlock()
	s.tell(Update{Task: t, Run: r, Pending: pending})
	return r
}

// TaskHost is the worker the task runs on; "" for a local task.
func (r *Run) TaskHost() string { return r.t.Host } // never changes

func (r *Run) remote() *remoteMoon {
	rm, _ := r.mo.(*remoteMoon)
	return rm
}

// retry starts task-run again for a remote task that failed: from the last
// commit it pushed, on the same branch.
func (s *Supervisor) retry(ctx context.Context, r *Run) error {
	r.mu.Lock()
	if r.t.Status != Failed {
		r.mu.Unlock()
		return &Error{CodeInvalidTransition, i18n.Sprintf("task %s is %s; only a failed remote task can be retried", r.t.ID, r.t.Status)}
	}
	base, from := r.t.Base, r.t.Pushed
	r.t.Status, r.t.ResumeTo, r.t.UpdatedAt = Working, "", s.cfg.Now().UTC()
	r.changedLocked(nil)
	r.mu.Unlock()
	if err := r.remote().connect(ctx, base, from); err != nil {
		r.fail(err)
		return err
	}
	return nil
}

// remoteMoon is a task's moon on a worker: the Run drives it like a local
// one, and it speaks the task-run protocol.
type remoteMoon struct {
	r      *Run
	spec   moonspec.Moon
	events chan moon.Event

	mu        sync.Mutex
	conn      *remote.Conn
	pipe      *Pipe
	state     moon.State
	usage     provider.Usage
	ending    bool     // we asked task-run to stop
	committed []string // the files of the commits since the last report
	lastSHA   string
}

func (m *remoteMoon) Spec() moonspec.Moon       { return m.spec }
func (m *remoteMoon) Events() <-chan moon.Event { return m.events }

func (m *remoteMoon) State() moon.State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *remoteMoon) Usage() provider.Usage {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.usage
}

// connect starts task-run and sends the spec: a new task from base, or a
// retry from the commit from.
func (m *remoteMoon) connect(ctx context.Context, base, from string) error {
	r := m.r
	url, err := r.s.cfg.Trees.RemoteURL(ctx, r.t.Repo)
	if err != nil {
		return err
	}
	prompt := r.t.Prompt
	if from != "" {
		prompt = retryPrompt(r.t.Prompt)
	}
	pipe, err := r.s.cfg.Dial(ctx, r.t.Host)
	if err != nil {
		return &Error{remote.CodeConnectionLost, i18n.Sprintf("can't reach worker %s: %v", r.t.Host, err)}
	}
	c := remote.NewConn(pipe.Out, pipe.In)
	spec := remote.Spec{ID: r.t.ID, Branch: r.t.Branch, RepoURL: url, Base: base, ResumeFrom: from, Moon: r.t.Moon, Prompt: prompt}
	if err := c.Send(remote.TypeTask, spec); err != nil {
		pipe.Close()
		return &Error{remote.CodeConnectionLost, i18n.Sprintf("can't reach worker %s: %v", r.t.Host, err)}
	}
	m.mu.Lock()
	m.conn, m.pipe, m.ending, m.state = c, pipe, false, moon.Running
	m.mu.Unlock()
	m.emit(moon.Event{Kind: moon.EventTurnStart, Text: prompt})
	m.emit(moon.Event{Kind: moon.EventState, State: moon.Running})
	go m.read(c, pipe)
	return nil
}

// retryPrompt is a retry's first turn: the clone has the pushed work, not
// the conversation.
func retryPrompt(prompt string) string {
	return "An earlier run of this task stopped before it finished. Its work, as far as it was pushed, is checked out here. Carry on with the task:\n\n" + prompt
}

// Send is a follow-up turn.
func (m *remoteMoon) Send(_ context.Context, text string) error {
	m.mu.Lock()
	c := m.conn
	if c == nil {
		m.mu.Unlock()
		return errors.New(i18n.Sprintf("task %s isn't connected to %s; `moons tasks resume %s` starts it again", m.r.t.ID, m.r.t.Host, m.r.t.ID))
	}
	m.state = moon.Running
	m.mu.Unlock()
	if err := c.Send(remote.TypeSend, remote.Send{Text: text}); err != nil {
		return err
	}
	m.emit(moon.Event{Kind: moon.EventTurnStart, Text: text})
	m.emit(moon.Event{Kind: moon.EventState, State: moon.Running})
	return nil
}

// Cancel does nothing: task-run can't stop a turn and go on. Cancelling
// the task (end) stops it.
func (m *remoteMoon) Cancel() {}

// end asks task-run to stop: it commits and pushes what the task changed.
// It waits for task-run to end, at most until ctx does.
func (m *remoteMoon) end(ctx context.Context) {
	m.mu.Lock()
	c, pipe := m.conn, m.pipe
	m.ending = true
	m.mu.Unlock()
	if c == nil {
		return
	}
	_ = c.Send(remote.TypeCancel, nil)
	for {
		m.mu.Lock()
		gone := m.conn == nil
		m.mu.Unlock()
		if gone {
			return
		}
		select {
		case <-ctx.Done():
			pipe.Close()
			return
		case <-m.r.stop:
			pipe.Close()
			return
		case <-afterShort():
		}
	}
}

// hangUp closes the connection, for when the app stops.
func (m *remoteMoon) hangUp() {
	m.mu.Lock()
	pipe := m.pipe
	m.ending = true
	m.mu.Unlock()
	if pipe != nil {
		pipe.Close()
	}
}

func (m *remoteMoon) emit(e moon.Event) {
	select {
	case m.events <- e:
	case <-m.r.stop:
	}
}

func (m *remoteMoon) setState(s moon.State) {
	m.mu.Lock()
	m.state = s
	m.mu.Unlock()
	m.emit(moon.Event{Kind: moon.EventState, State: s})
}

// read turns task-run's lines into the task's events and updates until it
// ends. A connection that ends without task-run saying why fails the task.
func (m *remoteMoon) read(c *remote.Conn, pipe *Pipe) {
	r := m.r
	var failed *remote.Failed
	var readErr error
loop:
	for {
		e, err := c.Read()
		if err != nil {
			readErr = err
			break
		}
		switch e.Type {
		case remote.TypeEvent:
			var w remote.Event
			if remote.Decode(e, &w) != nil {
				continue
			}
			ev := w.Moon(r.t.ID)
			ev.Text = clean(ev.Text)
			switch ev.Kind {
			case moon.EventPermission, moon.EventError:
				continue // never asked here; a failure comes as failed
			case moon.EventState:
				m.mu.Lock()
				m.state = ev.State
				m.mu.Unlock()
			case moon.EventTurnDone:
				if ev.Usage != nil {
					m.mu.Lock()
					m.usage.In += ev.Usage.In
					m.usage.Out += ev.Usage.Out
					m.usage.CostUSD += ev.Usage.CostUSD
					m.mu.Unlock()
				}
			}
			m.emit(ev)
		case remote.TypeCommitted:
			var cm remote.Committed
			if remote.Decode(e, &cm) == nil && shaOK(cm.SHA) {
				m.mu.Lock()
				m.lastSHA = cm.SHA
				m.committed = appendNew(m.committed, cm.Files...)
				m.mu.Unlock()
				r.mu.Lock()
				r.t.Commits = append(r.t.Commits, cm.SHA)
				r.saveLocked()
				r.mu.Unlock()
			}
		case remote.TypePushed:
			var p remote.Pushed
			if remote.Decode(e, &p) == nil && shaOK(p.SHA) {
				r.mu.Lock()
				r.t.Pushed = p.SHA
				r.saveLocked()
				r.mu.Unlock()
			}
		case remote.TypeReported:
			var rep remote.Reported
			if remote.Decode(e, &rep) == nil {
				m.reported(rep)
			}
		case remote.TypePaused:
			var p remote.Paused
			if remote.Decode(e, &p) == nil {
				m.paused(clean(p.Reason))
			}
		case remote.TypeFailed:
			var f remote.Failed
			if remote.Decode(e, &f) == nil {
				failed = &f
			}
			break loop
		}
	}
	pipe.Close()
	m.mu.Lock()
	ending := m.ending
	m.conn, m.pipe = nil, nil
	m.mu.Unlock()
	m.setState(moon.Idle)
	switch {
	case ending:
	case failed != nil:
		r.fail(errors.New(i18n.Sprintf("worker %s: %s", r.t.Host, clean(failed.Error))))
	default:
		why := i18n.T("the connection closed")
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			why = readErr.Error()
		}
		r.fail(&Error{remote.CodeConnectionLost, i18n.Sprintf("lost task %s on %s: %s. Its branch keeps what was pushed; `moons tasks resume %s` starts it again", r.t.ID, r.t.Host, why, r.t.ID)})
	}
}

// reported ends a turn: the report, and the commits since the last one.
func (m *remoteMoon) reported(rep remote.Reported) {
	m.mu.Lock()
	files, sha := m.committed, m.lastSHA
	m.committed, m.lastSHA = nil, ""
	m.state = moon.Idle
	m.mu.Unlock()
	reply := clean(rep.Report)
	m.emit(moon.Event{Kind: moon.EventTurnDone, Text: reply})
	m.emit(moon.Event{Kind: moon.EventState, State: moon.Idle})
	r := m.r
	r.mu.Lock()
	defer r.mu.Unlock()
	r.t.SetReport(reply)
	r.t.UpdatedAt = r.s.cfg.Now().UTC()
	if r.t.Status == Working {
		_ = r.t.To(Reported, r.s.cfg.Now())
	}
	r.changedLocked(&Report{Reply: r.t.Report, Commit: sha, Files: files})
}

// paused is a secret the worker found in the task's changes.
func (m *remoteMoon) paused(reason string) {
	r := m.r
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.s.cfg.Now()
	text := i18n.Sprintf("a secret in the changes of task %s on %s: %s", r.t.ID, r.t.Host, reason)
	id := alertID()
	_ = r.s.cfg.Store.Moon(r.t.ID).Pause(r.t.Moon, store.Pause{By: "watcher", Reason: text, AlertID: id, TS: now.UTC()})
	if r.t.Status != Paused {
		_ = r.t.To(Paused, now)
	}
	r.alertWith(id, watch.Hit{Rule: watch.SecretLeak, Severity: watch.High, What: i18n.T("a secret")}, watch.Paused, text)
	r.changedLocked(&Report{Note: text})
}

// checkFetched is the second secret check on what a remote task pushed,
// before its merge: the worker's word isn't taken for it.
func (r *Run) checkFetchedLocked(ctx context.Context) error {
	trees := r.s.cfg.Trees
	if r.t.Pushed == "" { // nothing pushed: the merge only closes the task
		return trees.SetTaskBranch(ctx, r.t.ID, r.t.Base)
	}
	diff, err := trees.FetchTask(ctx, r.t.Repo, r.t.ID, r.t.Base, r.t.Pushed)
	if err != nil {
		return err
	}
	_, hits := watch.Scan(watch.Reply, added(diff))
	for _, h := range hits {
		if h.Rule == watch.SecretLeak && h.Severity == watch.High {
			text := i18n.Sprintf("%s in what task %s pushed from %s", h.What, r.t.ID, r.t.Host)
			r.alertWith(alertID(), h, watch.Alerted, text)
			return &Error{CodeInvalidTransition, i18n.Sprintf("watcher: %s; nothing was merged. Reject the task, or remove the secret from %s and rotate it", text, r.t.Branch)}
		}
	}
	return trees.SetTaskBranch(ctx, r.t.ID, r.t.Pushed)
}

// clean keeps text from a worker printable: no terminal escapes.
func clean(s string) string {
	return strings.Map(func(c rune) rune {
		if c == '\n' || c == '\t' || c >= ' ' && c != 0x7f && (c < 0x80 || c > 0x9f) {
			return c
		}
		return -1
	}, s)
}

func shaOK(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	return strings.Trim(s, "0123456789abcdef") == ""
}

func appendNew(list []string, more ...string) []string {
	for _, f := range more {
		if !contains(list, f) {
			list = append(list, f)
		}
	}
	return list
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
