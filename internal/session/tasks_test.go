package session

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// fakeTask is a task on the server.
type fakeTask struct {
	*fakeMoon
	of, chat string
	mu       sync.Mutex
	status   string
}

func (t *fakeTask) TaskOf() string   { return t.of }
func (t *fakeTask) TaskChat() string { return t.chat }
func (t *fakeTask) TaskStatus() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}

type fakeTasks struct {
	mu      sync.Mutex
	tasks   []tui.Moon
	updates chan tui.TaskUpdate
	done    []string
}

func (d *fakeTasks) Resolve(_ context.Context, id, name string) (tui.Moon, string, error) {
	t := &fakeTask{fakeMoon: &fakeMoon{name: "t_cccccccccccc", events: make(chan moon.Event, 16)}, of: name, status: "working"}
	d.mu.Lock()
	d.tasks = append(d.tasks, t)
	d.done = append(d.done, "resolve "+id+" "+name)
	d.mu.Unlock()
	return t, "", nil
}

func (d *fakeTasks) Delegate(_ context.Context, name, prompt, chat string) (tui.Moon, string, error) {
	t := &fakeTask{fakeMoon: &fakeMoon{name: "t_bbbbbbbbbbbb", events: make(chan moon.Event, 16)}, of: name, chat: chat, status: "working"}
	d.mu.Lock()
	d.tasks = append(d.tasks, t)
	d.mu.Unlock()
	return t, "a note", nil
}
func (d *fakeTasks) Tasks() []tui.Moon {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]tui.Moon(nil), d.tasks...)
}
func (d *fakeTasks) Updates() <-chan tui.TaskUpdate { return d.updates }
func (d *fakeTasks) do(what string) error {
	d.mu.Lock()
	d.done = append(d.done, what)
	d.mu.Unlock()
	return nil
}
func (d *fakeTasks) Cancel(_ context.Context, id string) error  { return d.do("cancel " + id) }
func (d *fakeTasks) Discard(_ context.Context, id string) error { return d.do("discard " + id) }
func (d *fakeTasks) Resume(_ context.Context, id string) error  { return d.do("resume " + id) }
func (d *fakeTasks) Approve(_ context.Context, id, commit, note string) (tui.TaskMerge, error) {
	return tui.TaskMerge{Into: "main", Commit: "abc"}, d.do("approve " + id + " " + commit + " " + note)
}
func (d *fakeTasks) Reject(_ context.Context, id, commit, text string) error {
	return d.do("reject " + id + " " + commit + " " + text)
}

// reviewingTasks is fakeTasks with a review that waits for its turn.
type reviewingTasks struct {
	*fakeTasks
	asked chan mission.ReviewRequest
	reply chan mission.TaskReview
}

func (d *reviewingTasks) ReviewTask(ctx context.Context, q mission.ReviewRequest) (mission.TaskReview, error) {
	d.asked <- q
	select {
	case v := <-d.reply:
		return v, nil
	case <-ctx.Done():
		return mission.TaskReview{}, ctx.Err()
	}
}

func (d *reviewingTasks) ApproveInto(_ context.Context, id, commit string, into mission.Target, note string) (tui.TaskMerge, error) {
	return tui.TaskMerge{Into: into.Branch, Commit: "new"}, d.do("into " + id + " " + commit + " " + into.Branch + " " + into.Commit + " " + note)
}

func (d *reviewingTasks) AnswerGate(_ context.Context, approval, run, step string, yes bool, note string) (string, error) {
	return "answered", d.do(fmt.Sprintf("gate %s %s %s %v %s", approval, run, step, yes, note))
}

// A gate's answer names the question it was given to.
func TestGateAnswerOverTheWire(t *testing.T) {
	r := newRig(t)
	d := &reviewingTasks{fakeTasks: &fakeTasks{updates: make(chan tui.TaskUpdate, 1)}}
	r.srv.Sess.Tasks = d
	r.srv.Start(r.ctx)
	g := r.attach(t).Delegator().(tui.GateAnswerer)
	if text, err := g.AnswerGate(context.Background(), "a_1", "w_1", "ok", false, "not yet"); err != nil || text != "answered" || d.done[0] != "gate a_1 w_1 ok false not yet" {
		t.Errorf("%q %v %v", text, err, d.done)
	}
	if _, err := g.AnswerGate(context.Background(), "", "w_1", "ok", true, ""); err == nil || len(d.done) != 1 {
		t.Errorf("an answer to no question in particular: %v", d.done)
	}
}

// Mission-control US-3: an attached terminal gets the review the server
// made, whole, and other requests don't wait for it.
func TestReviewOverTheWire(t *testing.T) {
	r, ctx := newRig(t), context.Background()
	d := &reviewingTasks{fakeTasks: &fakeTasks{updates: make(chan tui.TaskUpdate, 1)}, asked: make(chan mission.ReviewRequest, 1), reply: make(chan mission.TaskReview)}
	r.srv.Sess.Tasks = d
	r.srv.Start(r.ctx)
	c := r.attach(t).Delegator().(tui.Reviewer)

	want := mission.TaskReview{Task: "t_aaaaaaaaaaaa", Moon: "moon-a", Report: "done", Commit: "abc", Checked: true,
		Into: mission.Target{Branch: "main", Commit: "def"}, Commits: 2, Blockers: []mission.Blocker{{Code: "dirty_checkout", Text: "x"}},
		Trial: mission.TrialConflicts, Conflicts: []string{"a.go"}, TotalFiles: 1, Added: 3, Next: 7, FiltersOff: []string{"lfs"},
		Files: []mission.ReviewFile{{Path: "a.go", Status: "M", Added: 3}},
		Patch: &mission.ReviewPatch{ReviewFile: mission.ReviewFile{Path: "a.go", Status: "M"}, Text: "+x", Bytes: 2, Complete: true, Redacted: true}}
	q := mission.ReviewRequest{Task: "t_aaaaaaaaaaaa", Path: "a.go", Offset: 5, Commit: "abc"}
	got := make(chan mission.TaskReview, 1)
	go func() {
		v, err := c.ReviewTask(ctx, q)
		if err != nil {
			t.Error(err)
		}
		got <- v
	}()
	if asked := next(t, d.asked); asked != q {
		t.Errorf("asked %+v", asked)
	}
	// The review still runs, and the approval goes through.
	if m, err := c.ApproveInto(ctx, "t_aaaaaaaaaaaa", "abc", want.Into, "ok"); err != nil || m.Into != "main" || d.done[0] != "into t_aaaaaaaaaaaa abc main def ok" {
		t.Fatalf("%+v %v %v", m, err, d.done)
	}
	d.reply <- want
	if v := next(t, got); !reflect.DeepEqual(v, want) {
		t.Errorf("got %+v", v)
	}
}

// US-39 over serve/attach: the snapshot has the tasks; their chats, status
// changes and reports reach the client; it delegates, sends and cancels.
func TestTasksOverTheWire(t *testing.T) {
	r := newRig(t)
	restored := &fakeTask{fakeMoon: &fakeMoon{name: "t_aaaaaaaaaaaa", events: make(chan moon.Event, 16)}, of: "moon-a", chat: "moon-a", status: "paused"}
	ft := &fakeTasks{tasks: []tui.Moon{restored}, updates: make(chan tui.TaskUpdate, 16)}
	r.srv.Sess.Tasks = ft
	r.srv.Sess.AutoApprove = true
	r.srv.Start(r.ctx) // again, now with tasks
	c := r.attach(t)
	if !c.AutoApproving() {
		t.Error("the client doesn't know the server auto-approves")
	}
	d := c.Delegator()
	got := d.Tasks()
	if len(got) != 1 || got[0].Name() != "t_aaaaaaaaaaaa" {
		t.Fatalf("tasks %v", got)
	}
	tr := got[0].(interface {
		TaskOf() string
		TaskStatus() string
	})
	if tr.TaskOf() != "moon-a" || tr.TaskStatus() != "paused" {
		t.Errorf("task %s %s", tr.TaskOf(), tr.TaskStatus())
	}
	// Its chat events arrive under the task's name.
	restored.events <- moon.Event{Moon: "t_aaaaaaaaaaaa", Kind: moon.EventDelta, Text: "hi"}
	if e := next(t, got[0].Events()); e.Text != "hi" || e.Moon != "t_aaaaaaaaaaaa" {
		t.Errorf("event %+v", e)
	}
	// A status change and a report.
	ft.updates <- tui.TaskUpdate{ID: "t_aaaaaaaaaaaa", Moon: "moon-a", Status: "reported", Chat: "moon-a", Task: restored, Pending: true,
		Report: &tui.TaskReport{Reply: "done", Commit: "abc", Files: []string{"a.go"}}}
	u := next(t, d.Updates())
	if u.Status != "reported" || u.Report == nil || u.Report.Commit != "abc" || u.Report.Files[0] != "a.go" || u.Task == nil || !u.Pending {
		t.Fatalf("update %+v", u)
	}
	if !got[0].(interface{ TaskPending() bool }).TaskPending() {
		t.Error("not pending on the client")
	}
	// US-40: approve and reject from the client.
	if m, err := d.Approve(context.Background(), "t_aaaaaaaaaaaa", "abc", "ok"); err != nil || m.Into != "main" || m.Commit != "abc" {
		t.Fatalf("%+v %v", m, err)
	}
	if err := d.Reject(context.Background(), "t_aaaaaaaaaaaa", "abc", "smaller"); err != nil {
		t.Fatal(err)
	}
	if tr.TaskStatus() != "reported" {
		t.Errorf("status %s", tr.TaskStatus())
	}
	// Delegating from the client.
	nt, note, err := d.Delegate(context.Background(), "moon-a", "do it", "moon-a")
	if err != nil || note != "a note" || nt.Name() != "t_bbbbbbbbbbbb" {
		t.Fatalf("%v %q %v", err, note, nt)
	}
	if err := nt.Send(context.Background(), "more"); err != nil {
		t.Fatal(err)
	}
	ft.mu.Lock()
	sent := ft.tasks[1].(*fakeTask).fakeMoon
	ft.mu.Unlock()
	waitFor(t, func() bool {
		sent.mu.Lock()
		defer sent.mu.Unlock()
		return len(sent.sent) == 1 && sent.sent[0] == "more"
	})
	for _, f := range []func(context.Context, string) error{d.Cancel, d.Resume, d.Discard} {
		if err := f(context.Background(), "t_bbbbbbbbbbbb"); err != nil {
			t.Fatal(err)
		}
	}
	ft.mu.Lock()
	if len(ft.done) != 5 || ft.done[0] != "approve t_aaaaaaaaaaaa abc ok" || ft.done[1] != "reject t_aaaaaaaaaaaa abc smaller" || ft.done[4] != "discard t_bbbbbbbbbbbb" {
		t.Errorf("done %v", ft.done)
	}
	ft.mu.Unlock()
	// Removed.
	ft.updates <- tui.TaskUpdate{ID: "t_bbbbbbbbbbbb", Moon: "moon-a", Status: "approved", Note: "auto-approved: merge"}
	if u := next(t, d.Updates()); u.Note != "auto-approved: merge" {
		t.Errorf("note %+v", u)
	}
	ft.updates <- tui.TaskUpdate{ID: "t_bbbbbbbbbbbb", Moon: "moon-a", Removed: true}
	if u := next(t, d.Updates()); !u.Removed || u.Task != nil {
		t.Errorf("removed %+v", u)
	}
	if len(d.Tasks()) != 1 {
		t.Errorf("tasks %v", d.Tasks())
	}
	// US-50: /resolve crosses, and its task joins the client's.
	rt, _, err := d.Resolve(context.Background(), "t_aaaaaaaaaaaa", "moon-a")
	if err != nil || rt == nil || rt.Name() != "t_cccccccccccc" {
		t.Fatalf("resolve %v %v", rt, err)
	}
	ft.mu.Lock()
	if last := ft.done[len(ft.done)-1]; last != "resolve t_aaaaaaaaaaaa moon-a" {
		t.Errorf("done %v", ft.done)
	}
	ft.mu.Unlock()
	if len(d.Tasks()) != 2 {
		t.Errorf("tasks after resolve %v", d.Tasks())
	}
	// Tasks show in an attached TUI's options.
	if len(Options(context.Background(), c)) == 0 {
		t.Error("no options")
	}
}

func (d *reviewingTasks) TaskReport(_ context.Context, q mission.ReportRequest) (mission.ReportPage, error) {
	return mission.ReportPage{Task: q.Task, Moon: "moon-a", Version: q.Version, Offset: q.Offset, Text: "whole", Next: 9, Bytes: 20, Partial: true, At: time.Now()}, nil
}

func TestReportOverTheWire(t *testing.T) {
	r, ctx := newRig(t), context.Background()
	d := &reviewingTasks{fakeTasks: &fakeTasks{updates: make(chan tui.TaskUpdate, 1)}}
	r.srv.Sess.Tasks = d
	r.srv.Start(r.ctx)
	c := r.attach(t).Delegator().(tui.Reporter)
	p, err := c.TaskReport(ctx, mission.ReportRequest{Task: "t_aaaaaaaaaaaa", Offset: 5, Version: "v"})
	if err != nil || p.Task != "t_aaaaaaaaaaaa" || p.Offset != 5 || p.Version != "v" || p.Text != "whole" || p.Next != 9 || !p.Partial || time.Since(p.At).Abs() > time.Minute {
		t.Errorf("%+v %v", p, err)
	}
	r.srv.Sess.Tasks = d.fakeTasks
	if _, err := c.TaskReport(ctx, mission.ReportRequest{Task: "t_aaaaaaaaaaaa"}); err == nil {
		t.Error("a session without reports must say so")
	}
	if len(d.done) != 0 {
		t.Errorf("reading did %v", d.done)
	}
}

func (d *reviewingTasks) Git(_ context.Context, q mission.GitRequest) (mission.GitPage, error) {
	return mission.GitPage{Head: q.Head, Version: q.Version, Offset: q.Offset, Patch: &mission.ReviewPatch{ReviewFile: mission.ReviewFile{Path: q.Path}, Text: q.Task}, Moved: q.Uncommitted}, nil
}

func TestGitOverTheWire(t *testing.T) {
	r, ctx := newRig(t), context.Background()
	d := &reviewingTasks{fakeTasks: &fakeTasks{updates: make(chan tui.TaskUpdate, 1)}}
	r.srv.Sess.Tasks = d
	r.srv.Start(r.ctx)
	c := r.attach(t).Delegator().(tui.GitReader)
	p, err := c.Git(ctx, mission.GitRequest{Task: "t_aaaaaaaaaaaa", Uncommitted: true, Path: "a\nb", Offset: 5, Head: "h", Version: "v"})
	if err != nil || p.Head != "h" || p.Version != "v" || p.Offset != 5 || !p.Moved || p.Patch == nil || p.Patch.Path != "a\nb" || p.Patch.Text != "t_aaaaaaaaaaaa" {
		t.Errorf("%+v %v", p, err)
	}
	r.srv.Sess.Tasks = d.fakeTasks
	if _, err := c.Git(ctx, mission.GitRequest{}); err == nil {
		t.Error("a session without Git must say so")
	}
	if len(d.done) != 0 {
		t.Errorf("reading did %v", d.done)
	}
}

func (d *reviewingTasks) Evidence(_ context.Context, q mission.EvidenceRequest) (mission.EvidencePage, error) {
	if q.Run != "" {
		return mission.EvidencePage{Text: &mission.RunText{Text: q.Run, Offset: q.Offset, Complete: q.Log}}, nil
	}
	return mission.EvidencePage{TotalRuns: 9, Runs: []mission.SavedRun{{ID: "op_1", At: time.Now()}}, Watcher: true, Alerts: []mission.Alert{{ID: "a_1", At: time.Now()}}}, nil
}

func TestEvidenceOverTheWire(t *testing.T) {
	r, ctx := newRig(t), context.Background()
	d := &reviewingTasks{fakeTasks: &fakeTasks{updates: make(chan tui.TaskUpdate, 1)}}
	r.srv.Sess.Tasks = d
	r.srv.Start(r.ctx)
	c := r.attach(t).Delegator().(tui.EvidenceReader)
	p, err := c.Evidence(ctx, mission.EvidenceRequest{})
	if err != nil || p.TotalRuns != 9 || len(p.Runs) != 1 || len(p.Alerts) != 1 || !p.Watcher || time.Since(p.Runs[0].At).Abs() > time.Minute || time.Since(p.Alerts[0].At).Abs() > time.Minute {
		t.Errorf("%+v %v", p, err)
	}
	p, err = c.Evidence(ctx, mission.EvidenceRequest{Run: "op_1", Log: true, Offset: 4})
	if err != nil || p.Text == nil || p.Text.Text != "op_1" || p.Text.Offset != 4 || !p.Text.Complete {
		t.Errorf("%+v %v", p, err)
	}
	r.srv.Sess.Tasks = d.fakeTasks
	if _, err := c.Evidence(ctx, mission.EvidenceRequest{}); err == nil {
		t.Error("a session without evidence must say so")
	}
	if len(d.done) != 0 {
		t.Errorf("reading did %v", d.done)
	}
}

// slowTask is a task that takes a while to describe, as on a busy machine.
type slowTask struct{ *fakeTask }

func (t slowTask) Spec() moonspec.Moon {
	time.Sleep(50 * time.Millisecond)
	return t.fakeTask.Spec()
}

// startsAsking delegates a task that asks for a permission at once.
type startsAsking struct{ *fakeTasks }

func (d startsAsking) start(name, chat string) tui.Moon {
	id := "t_dddddddddddd"
	t := slowTask{&fakeTask{fakeMoon: &fakeMoon{name: id, events: make(chan moon.Event, 16)}, of: name, chat: chat, status: "working"}}
	t.events <- moon.Event{Moon: id, Kind: moon.EventTurnStart}
	t.events <- moon.Event{Moon: id, Kind: moon.EventPermission, Perm: &provider.Permission{Tool: "Bash", Summary: "make deploy", Reply: func(bool) {}}}
	d.mu.Lock()
	d.tasks = append(d.tasks, t)
	d.mu.Unlock()
	d.updates <- tui.TaskUpdate{ID: id, Moon: name, Status: "working", Chat: chat, Task: t}
	return t
}

func (d startsAsking) Delegate(_ context.Context, name, _, chat string) (tui.Moon, string, error) {
	return d.start(name, chat), "", nil
}

// A client knows a new task before the task's first events: a permission it
// asks for at once reaches every client, whoever started the task.
func TestNewTaskIsKnownBeforeItsEvents(t *testing.T) {
	asked := func(t *testing.T, c *Remote) {
		t.Helper()
		u := next(t, c.Delegator().Updates())
		if u.Task == nil {
			t.Fatalf("update %+v", u)
		}
		for _, want := range []moon.EventKind{moon.EventTurnStart, moon.EventPermission} {
			if e := next(t, u.Task.Events()); e.Kind != want {
				t.Fatalf("got %v, want %v", e.Kind, want)
			}
		}
	}
	for _, by := range []string{"client", "server"} {
		t.Run(by, func(t *testing.T) {
			r := newRig(t)
			d := startsAsking{&fakeTasks{updates: make(chan tui.TaskUpdate, 16)}}
			r.srv.Sess.Tasks = d
			r.srv.Start(r.ctx)
			a, b := r.attach(t), r.attach(t)
			if by == "server" { // a goal's step
				d.start("moon-a", "moon-a")
			} else if _, _, err := a.Delegator().Delegate(context.Background(), "moon-a", "deploy", "moon-a"); err != nil {
				t.Fatal(err)
			}
			asked(t, a)
			asked(t, b)
		})
	}
}
