package session

import (
	"encoding/json"
	"net"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

type fakeOverview struct {
	mu    sync.Mutex
	o     mission.Overview
	reads int
}

func (f *fakeOverview) read() mission.Overview {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	o := f.o
	o.At = time.Now()
	return o
}

func (f *fakeOverview) set(status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.o.Goals = mission.Section[mission.Goal]{Read: true, Items: []mission.Goal{{ID: "g_1", Status: status, Steps: []mission.Step{{N: 1, Title: "One", Status: "done"}}}}}
}

func (f *fakeOverview) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

func overviewRig(t *testing.T) (*rig, *fakeOverview) {
	r, f := newRig(t), &fakeOverview{}
	f.set("running")
	r.srv.Sess.Overview = f.read
	r.srv.overviewEvery = 5 * time.Millisecond
	r.srv.Start(r.ctx)
	return r, f
}

func goalStatus(c *Remote) string {
	o := c.OverviewState()()
	if len(o.Goals.Items) != 1 {
		return ""
	}
	return o.Goals.Items[0].Status
}

// Every terminal gets the overview when it attaches and when it changes, the
// same one the server reads.
func TestOverviewOverTheWire(t *testing.T) {
	r, f := overviewRig(t)
	time.Sleep(30 * time.Millisecond)
	if n := f.count(); n != 0 {
		t.Errorf("read %d times with nobody attached", n)
	}
	a := r.attach(t)
	if goalStatus(a) != "running" {
		t.Fatalf("on attach: %+v", a.OverviewState()())
	}
	f.set("stopped")
	b := r.attach(t) // its welcome read the change first
	waitFor(t, func() bool { return goalStatus(a) == "stopped" && goalStatus(b) == "stopped" })
	got, want := b.OverviewState()(), f.read()
	got.At, want.At = time.Time{}, time.Time{}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	// Readings that find nothing new still move the time.
	at := a.OverviewState()().At
	waitFor(t, func() bool { return a.OverviewState()().At.After(at) })
}

// A reading that found nothing new carries only that.
func TestUnchangedOverviewIsSmall(t *testing.T) {
	f := &fakeOverview{}
	f.set("running")
	s := &Server{Sess: &Local{Overview: f.read}}
	if s.nextOverview().Overview == nil {
		t.Fatal("the first reading is missing")
	}
	if b, _ := json.Marshal(s.nextOverview()); string(b) != "{}" {
		t.Errorf("unchanged: %s", b)
	}
	s.welcomeOverview() // a client may have an older one on its way
	if s.nextOverview().Overview == nil {
		t.Error("not sent whole after a welcome")
	}
	f.set("done")
	if m := s.nextOverview(); m.Overview == nil || m.Overview.Goals.Items[0].Status != "done" {
		t.Errorf("changed: %+v", m)
	}
}

func TestNoOverview(t *testing.T) {
	if r := newRig(t); r.attach(t).OverviewState() != nil {
		t.Error("a server without an overview says it has one")
	}
}

// A terminal that attaches in the middle of a turn knows what the moon did
// last, and times are on its own clock.
func TestLastEventAndClock(t *testing.T) {
	r := newRig(t)
	at := time.Now().Add(-time.Minute)
	first := r.attach(t)
	r.moon.events <- moon.Event{Moon: "moon-a", Kind: moon.EventToolCall, Tool: &provider.ToolInfo{Name: "Bash", Input: "secret args"}, At: at}
	if e := next(t, first.Moons()[0].Events()); e.At.Sub(at).Abs() > 5*time.Second {
		t.Errorf("event at %v, want about %v", e.At, at)
	}
	l := r.attach(t).Moons()[0].(interface{ LastEvent() moon.Last }).LastEvent()
	if l.Kind != moon.EventToolCall || l.Tool != "Bash" || l.At.Sub(at).Abs() > 5*time.Second {
		t.Errorf("last %+v", l)
	}

	// A server whose clock is an hour ahead.
	a, b := net.Pipe()
	go func() {
		c := newConn(a, maxClientLine)
		_, _ = c.read()
		ahead := time.Now().Add(time.Hour)
		_ = c.send("", TypeWelcome, Snapshot{Now: ahead, Moons: []MoonInfo{{Last: &moon.Last{Kind: moon.EventDelta, At: ahead, Seen: ahead}}}}, "")
	}()
	c, err := Dial(b, "test", "host")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if l := c.moons[0].LastEvent(); time.Since(l.At).Abs() > 5*time.Second || time.Since(l.Seen).Abs() > 5*time.Second {
		t.Errorf("not on this clock: %+v", l)
	}
}

func (t *fakeTask) TaskFacts() mission.TaskFacts {
	return mission.TaskFacts{ParentKind: "goal", Parent: "g_1", Commit: "aaa"}
}

// A task's facts come in the snapshot and in the same message as its report.
func TestTaskFactsOverTheWire(t *testing.T) {
	r := newRig(t)
	task := &fakeTask{fakeMoon: &fakeMoon{name: "t_aaaaaaaaaaaa", events: make(chan moon.Event, 1)}, of: "moon-a", status: "working"}
	ft := &fakeTasks{tasks: []tui.Moon{task}, updates: make(chan tui.TaskUpdate, 1)}
	r.srv.Sess.Tasks = ft
	r.srv.Start(r.ctx)
	d := r.attach(t).Delegator()
	mo := d.Tasks()[0]
	if f := tui.FactsOf(mo); f != task.TaskFacts() {
		t.Errorf("snapshot %+v", f)
	}
	now := time.Now().UTC().Round(0)
	want := mission.TaskFacts{ParentKind: "goal", Parent: "g_1", Commit: "bbb", Approval: "a_1", Created: now, Updated: now, Request: "write", File: "a.md", Files: 2, Unchanged: true}
	ft.updates <- tui.TaskUpdate{ID: task.name, Status: "reported", Pending: true, Report: &tui.TaskReport{Commit: "bbb"}, Facts: want}
	if _, err := d.Approve(r.ctx, task.name, "bbb", "ok"); err != nil || ft.done[0] != "approve "+task.name+" bbb ok" {
		t.Errorf("approve %v %v", err, ft.done)
	}
	if u := next(t, d.Updates()); u.Facts != want || tui.FactsOf(mo) != want {
		t.Errorf("update %+v, task %+v", u.Facts, tui.FactsOf(mo))
	}
}
