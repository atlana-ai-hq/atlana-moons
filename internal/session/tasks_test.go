package session

import (
	"context"
	"sync"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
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
func (d *fakeTasks) Reject(_ context.Context, id, text string) error {
	return d.do("reject " + id + " " + text)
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
	if err := d.Reject(context.Background(), "t_aaaaaaaaaaaa", "smaller"); err != nil {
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
	if len(ft.done) != 5 || ft.done[0] != "approve t_aaaaaaaaaaaa abc ok" || ft.done[1] != "reject t_aaaaaaaaaaaa smaller" || ft.done[4] != "discard t_bbbbbbbbbbbb" {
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
