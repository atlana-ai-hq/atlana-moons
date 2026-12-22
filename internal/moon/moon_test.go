package moon

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// fakeDriver replies with a script per call and records the requests.
type fakeDriver struct {
	mu       sync.Mutex
	reqs     []provider.Request
	reply    func(n int, req provider.Request) ([]provider.Event, bool) // events, hang after them
	chatOnly bool                                                       // a driver that doesn't pass MCP servers to its model
}

func (f *fakeDriver) PassesMCP() bool { return !f.chatOnly }

func (f *fakeDriver) ID() string       { return "fake" }
func (f *fakeDriver) Provider() string { return "fake" }
func (f *fakeDriver) Check(context.Context) (provider.Status, error) {
	return provider.Status{State: provider.StateConnected}, nil
}

func (f *fakeDriver) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	f.mu.Lock()
	n := len(f.reqs)
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	evs, hang := f.reply(n, req)
	ch := make(chan provider.Event)
	go func() {
		defer close(ch)
		for _, e := range evs {
			select {
			case ch <- e:
			case <-ctx.Done():
				return
			}
		}
		if hang {
			<-ctx.Done()
		}
	}()
	return ch, nil
}

func text(s string) []provider.Event {
	return []provider.Event{
		{Kind: provider.EventTextDelta, Text: s},
		{Kind: provider.EventUsage, Usage: &provider.Usage{In: 10, Out: 5}},
		{Kind: provider.EventDone},
	}
}

func spec(maxTokens int) moonspec.Moon {
	return moonspec.Moon{
		Name: "moon-a", Provider: "claude",
		Context: moonspec.Context{MaxTokens: maxTokens, CompactAt: 0.8, KeepRecentTurns: 2},
		Goals:   moonspec.Goals{Purpose: "Owns the UI quality.", Tasks: []string{"Review UI changes", "Propose fixes"}},
	}
}

func newMoon(t *testing.T, s moonspec.Moon, d *fakeDriver, st *store.Store) *Moon {
	t.Helper()
	if st == nil {
		st = store.New(t.TempDir())
	}
	m, err := New(Config{Spec: s, Driver: d, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// until reads events until one of kind k arrives and returns everything read.
func until(t *testing.T, m *Moon, k EventKind) []Event {
	t.Helper()
	var got []Event
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e := <-m.Events():
			got = append(got, e)
			if e.Kind == k {
				return got
			}
		case <-timeout:
			t.Fatalf("no event %d; got %+v", k, got)
		}
	}
}

func waitState(t *testing.T, m *Moon, s State) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if m.State() == s {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("state %s, want %s", m.State(), s)
}

func TestTurnStreamsAndRecords(t *testing.T) {
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) { return text("hello"), false }}
	st := store.New(t.TempDir())
	m := newMoon(t, spec(60000), d, st)
	if m.State() != Idle {
		t.Fatal("new moon must be idle")
	}
	if err := m.Send(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	ev := until(t, m, EventTurnDone)
	var delta bool
	for _, e := range ev {
		delta = delta || (e.Kind == EventDelta && e.Text == "hello")
	}
	if !delta || ev[len(ev)-1].Text != "hello" {
		t.Errorf("events %+v", ev)
	}
	waitState(t, m, Idle)
	if u := m.Usage(); u.In != 10 || u.Out != 5 {
		t.Errorf("usage %+v", u)
	}
	// Goals are the system context.
	sys := d.reqs[0].System
	for _, want := range []string{"moon-a", "Owns the UI quality.", "- Review UI changes", "- Propose fixes"} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q:\n%s", want, sys)
		}
	}
	recs, _ := st.Log("moon-a")
	if len(recs) != 2 || recs[0].Role != store.RoleUser || recs[1].Text != "hello" || recs[1].Usage == nil {
		t.Errorf("log %+v", recs)
	}
	// A new Moon over the same store rebuilds the window.
	again := newMoon(t, spec(60000), d, st)
	if turns, _ := again.Turns(); len(turns) != 2 {
		t.Errorf("restored turns %+v", turns)
	}
}

func TestBusy(t *testing.T) {
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) { return nil, true }}
	m := newMoon(t, spec(60000), d, nil)
	_ = m.Send(context.Background(), "one")
	until(t, m, EventTurnStart)
	if err := m.Send(context.Background(), "two"); !IsBusy(err) {
		t.Errorf("want ErrBusy, got %v", err)
	}
	m.Cancel()
	until(t, m, EventCancelled)
}

func TestCancelGoesIdle(t *testing.T) {
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) {
		return []provider.Event{{Kind: provider.EventTextDelta, Text: "partial"}}, true
	}}
	m := newMoon(t, spec(60000), d, nil)
	_ = m.Send(context.Background(), "hi")
	until(t, m, EventDelta)
	m.Cancel()
	ev := until(t, m, EventCancelled)
	if ev[len(ev)-1].Text != "partial" {
		t.Errorf("cancelled event should carry the partial reply: %+v", ev)
	}
	waitState(t, m, Idle)
	// No usage came, but the cancelled call still counts (estimated).
	if u := m.Usage(); u.In == 0 || u.Out != len("partial")/4+1 {
		t.Errorf("cancelled call not counted: %+v", u)
	}
	// The moon can take a new turn after a cancel.
	d.reply = func(int, provider.Request) ([]provider.Event, bool) { return text("again"), false }
	if err := m.Send(context.Background(), "hi again"); err != nil {
		t.Fatal(err)
	}
	until(t, m, EventTurnDone)
}

func TestErrorState(t *testing.T) {
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) {
		return []provider.Event{{Kind: provider.EventError, Err: &provider.Error{Code: provider.CodeRateLimited, Message: "limit"}}}, false
	}}
	m := newMoon(t, spec(60000), d, nil)
	_ = m.Send(context.Background(), "hi")
	ev := until(t, m, EventError)
	if ev[len(ev)-1].Err == nil {
		t.Fatal("want an error")
	}
	waitState(t, m, Error)
	d.reply = func(int, provider.Request) ([]provider.Event, bool) { return text("ok"), false }
	if err := m.Send(context.Background(), "retry"); err != nil {
		t.Fatalf("a moon in error accepts a retry: %v", err)
	}
	until(t, m, EventTurnDone)
}

// long makes each turn ~500 tokens, so a 4000-token window compacts quickly.
var long = strings.Repeat("word ", 400)

func TestCompaction(t *testing.T) {
	d := &fakeDriver{reply: func(n int, req provider.Request) ([]provider.Event, bool) {
		if strings.HasPrefix(req.Messages[0].Text, "Summarize this conversation") {
			return text("SUMMARY"), false
		}
		return text(long), false
	}}
	st := store.New(t.TempDir())
	m := newMoon(t, spec(4000), d, st)
	var compacted *Event
	for i := 0; i < 6 && compacted == nil; i++ {
		_ = m.Send(context.Background(), long)
		for _, e := range until(t, m, EventTurnDone) {
			if e.Kind == EventCompacted {
				e := e
				compacted = &e
			}
		}
		waitState(t, m, Idle)
	}
	if compacted == nil || compacted.Text != "SUMMARY" || compacted.Turns == 0 {
		t.Fatalf("no compaction: %+v", compacted)
	}
	turns, summary := m.Turns()
	if summary != "SUMMARY" || len(turns) > 4 {
		t.Errorf("after compaction: %d turns, summary %q", len(turns), summary)
	}
	// The next request starts with the summary.
	_ = m.Send(context.Background(), "next")
	until(t, m, EventTurnDone)
	last := d.reqs[len(d.reqs)-1]
	if !strings.Contains(last.Messages[0].Text, "SUMMARY") {
		t.Errorf("summary not in context: %+v", last.Messages[0])
	}
	recs, _ := st.Log("moon-a")
	found := false
	for _, r := range recs {
		found = found || r.Role == store.RoleSummary
	}
	if !found {
		t.Error("no summary record in the log")
	}
	// A restart keeps the summary and only the turns after it.
	again := newMoon(t, spec(4000), d, st)
	if _, s := again.Turns(); s != "SUMMARY" {
		t.Errorf("restored summary %q", s)
	}
}

func TestCompactionFailureWarnsAndContinues(t *testing.T) {
	d := &fakeDriver{reply: func(n int, req provider.Request) ([]provider.Event, bool) {
		if strings.HasPrefix(req.Messages[0].Text, "Summarize this conversation") {
			return []provider.Event{{Kind: provider.EventError, Err: &provider.Error{Code: provider.CodeUnavailable, Message: "down"}}}, false
		}
		return text(long), false
	}}
	m := newMoon(t, spec(4000), d, nil)
	warned := false
	for i := 0; i < 6 && !warned; i++ {
		_ = m.Send(context.Background(), long)
		for _, e := range until(t, m, EventTurnDone) {
			warned = warned || (e.Kind == EventWarning && strings.Contains(e.Text, "compaction failed"))
		}
		waitState(t, m, Idle)
	}
	if !warned {
		t.Error("want a compaction warning")
	}
	if _, s := m.Turns(); s != "" {
		t.Errorf("summary must stay empty, got %q", s)
	}
}

// A moon has left Running before it reports how a turn ended, so a Send
// right after the end event starts the next turn instead of finding it
// busy. The state event still comes after the end event.
func TestEndOfTurnIsNotBusy(t *testing.T) {
	for _, c := range []struct {
		name   string
		reply  []provider.Event
		before EventKind // the last event before the end
		end    EventKind
		state  State
	}{
		{"done", text("ok"), EventDelta, EventTurnDone, Idle},
		{"error", []provider.Event{{Kind: provider.EventDone}}, EventTurnStart, EventError, Error}, // an empty reply
	} {
		t.Run(c.name, func(t *testing.T) {
			d := &fakeDriver{reply: func(n int, _ provider.Request) ([]provider.Event, bool) {
				if n == 0 {
					return c.reply, false
				}
				return text("next"), false
			}}
			m := newMoon(t, spec(60000), d, nil)
			// Unbuffered, the moon waits on each event until it is read,
			// so its state can be seen while the end event is held.
			m.events = make(chan Event)
			send := func(text string) <-chan error { // Send waits on its own first event
				errc := make(chan error, 1)
				go func() { errc <- m.Send(context.Background(), text) }()
				return errc
			}
			first := send("one")
			until(t, m, c.before)
			if err := <-first; err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(2 * time.Second); m.State() == Running; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("still running while it reports the end of its turn")
				}
			}
			if e := <-m.Events(); e.Kind != c.end {
				t.Fatalf("%+v", e)
			}
			if e := <-m.Events(); e.Kind != EventState || e.State != c.state {
				t.Fatalf("the end event wasn't followed by its state: %+v", e)
			}
			second := send("two")
			until(t, m, EventTurnDone)
			if err := <-second; err != nil {
				t.Fatal(err)
			}
			until(t, m, EventState)
		})
	}
}
