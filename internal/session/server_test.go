package session

import (
	"context"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/usage"
)

type fakeMoon struct {
	state  atomic.Value // a moon.State; idle when unset
	name   string
	mu     sync.Mutex
	sent   []string
	events chan moon.Event
}

func (m *fakeMoon) Name() string        { return m.name }
func (m *fakeMoon) Spec() moonspec.Moon { return moonspec.Moon{Name: m.name, Provider: "claude"} }
func (m *fakeMoon) State() moon.State {
	if s, ok := m.state.Load().(moon.State); ok {
		return s
	}
	return moon.Idle
}
func (m *fakeMoon) Usage() provider.Usage { return provider.Usage{In: 7} }
func (m *fakeMoon) Send(_ context.Context, t string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, t)
	return nil
}
func (m *fakeMoon) Cancel()                   {}
func (m *fakeMoon) Events() <-chan moon.Event { return m.events }

type fakeBus struct {
	mu   sync.Mutex
	hist []bus.ChannelMsg
	subs []chan bus.ChannelMsg
}

func (b *fakeBus) Channels() []moonspec.Channel { return []moonspec.Channel{{Name: "#dev"}} }
func (b *fakeBus) Members(string) []string      { return []string{"moon-a"} }
func (b *fakeBus) History(string) ([]bus.ChannelMsg, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]bus.ChannelMsg(nil), b.hist...), nil
}
func (b *fakeBus) Invite(string, string) error { return nil }
func (b *fakeBus) Post(_ string, m bus.ChannelMsg) error {
	b.mu.Lock()
	b.hist = append(b.hist, m)
	subs := b.subs
	b.mu.Unlock()
	for _, s := range subs {
		s <- m
	}
	return nil
}
func (b *fakeBus) Subscribe(string) (<-chan bus.ChannelMsg, func()) {
	c := make(chan bus.ChannelMsg, 16)
	b.mu.Lock()
	b.subs = append(b.subs, c)
	b.mu.Unlock()
	return c, func() {}
}

type fakeGroups struct{ events chan group.Event }

func (g *fakeGroups) Open(_ context.Context, s group.Spec) (group.Info, error) {
	return group.Info{ID: "g1", Topic: s.Topic, Members: s.Members, Status: group.Open}, nil
}
func (g *fakeGroups) Close(string, group.CloseReason) error          { return nil }
func (g *fakeGroups) Extend(context.Context, string, int, int) error { return nil }
func (g *fakeGroups) Resume(context.Context, string) error           { return nil }
func (g *fakeGroups) List() []group.Info                             { return nil }
func (g *fakeGroups) Get(string) (group.Info, bool)                  { return group.Info{}, false }
func (g *fakeGroups) Transcript(string) []group.Turn {
	return []group.Turn{{From: "moon-a", Text: "hi"}}
}
func (g *fakeGroups) Events() <-chan group.Event                   { return g.events }
func (g *fakeGroups) SummarizeGroup(context.Context, string) error { return nil }

type rig struct {
	srv  *Server
	moon *fakeMoon
	bus  *fakeBus
	ask  *tui.ScriptApprovals
	ctx  context.Context
}

func newRig(t *testing.T) *rig {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r := &rig{moon: &fakeMoon{name: "moon-a", events: make(chan moon.Event, 16)}, bus: &fakeBus{}, ask: tui.NewScriptApprovals(), ctx: ctx}
	r.srv = &Server{Sess: &Local{MoonList: []tui.Moon{r.moon}, Bus: r.bus, GroupManager: &fakeGroups{events: make(chan group.Event)}, ScriptAsk: r.ask,
		Report: func(usage.By) ([]usage.Row, error) { return []usage.Row{{}}, nil }}}
	r.srv.Start(ctx)
	return r
}

func (r *rig) attach(t *testing.T) *Remote {
	t.Helper()
	a, b := net.Pipe()
	go r.srv.Serve(r.ctx, a)
	rem, err := Dial(b, "test", "host")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rem.Close() })
	return rem
}

func next[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
	}
	var zero T
	return zero
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met")
}

func TestTwoClientsShareLiveState(t *testing.T) {
	r := newRig(t)
	c1, c2 := r.attach(t), r.attach(t)
	waitFor(t, func() bool { return r.srv.Clients() == 2 })
	if ms := c1.Moons(); len(ms) != 1 || ms[0].Name() != "moon-a" || ms[0].Usage().In != 7 || c1.Attached() != "host" {
		t.Fatalf("snapshot: %+v", ms)
	}
	r.moon.events <- moon.Event{Moon: "moon-a", Kind: moon.EventDelta, Text: "hel"}
	for _, c := range []*Remote{c1, c2} {
		if e := next(t, c.Moons()[0].Events()); e.Text != "hel" {
			t.Errorf("event %+v", e)
		}
	}
	if err := c2.Moons()[0].Send(context.Background(), "hi"); err != nil || r.moon.sent[0] != "hi" {
		t.Errorf("send: %v %v", err, r.moon.sent)
	}
	// Detaching one leaves the session and the other client running.
	c1.Close()
	waitFor(t, func() bool { return r.srv.Clients() == 1 })
	r.moon.events <- moon.Event{Moon: "moon-a", Kind: moon.EventDelta, Text: "lo"}
	if e := next(t, c2.Moons()[0].Events()); e.Text != "lo" {
		t.Errorf("after detach: %+v", e)
	}
	if err := c1.Moons()[0].Send(context.Background(), "x"); err != ErrDetached {
		t.Errorf("detached send: %v", err)
	}
	// Channels, groups and usage go through the server.
	sub, _ := c2.Channels().Subscribe("#dev")
	if err := c2.Channels().Post("#dev", bus.ChannelMsg{From: bus.User, Text: "note"}); err != nil {
		t.Fatal(err)
	}
	if m := next(t, sub); m.Text != "note" {
		t.Errorf("channel: %+v", m)
	}
	if h, err := c2.Channels().History("#dev"); err != nil || len(h) != 1 {
		t.Errorf("history %v %v", h, err)
	}
	info, err := c2.Groups().Open(context.Background(), group.Spec{Topic: "t", Members: []string{"a", "b"}})
	if err != nil || info.ID != "g1" {
		t.Errorf("open %+v %v", info, err)
	}
	if _, ok := c2.Groups().Get("g1"); !ok || len(c2.Groups().Transcript("g1")) != 1 {
		t.Error("group cache or transcript")
	}
	if rows, err := c2.Usage()(usage.By("moon")); err != nil || len(rows) != 1 {
		t.Errorf("usage %v %v", rows, err)
	}
}

func TestApprovalFirstAnswerWins(t *testing.T) {
	r := newRig(t)
	c1, c2 := r.attach(t), r.attach(t)
	waitFor(t, func() bool { return r.srv.Clients() == 2 })
	result := make(chan bool, 1)
	go func() {
		ok, _ := r.ask.Approve(context.Background(), scripts.Request{Moon: "moon-a", Script: moonspec.Script{Name: "lint"}})
		result <- ok
	}()
	m1 := next(t, c1.Approvals().Requests())
	m2 := next(t, c2.Approvals().Requests())
	m1.Reply <- true
	if !next(t, result) {
		t.Fatal("first answer lost")
	}
	// The other terminal is told, and its late answer goes nowhere.
	if e := next(t, c2.Moons()[0].Events()); e.Kind != moon.EventWarning || !strings.Contains(e.Text, "allowed") {
		t.Errorf("not told: %+v", e)
	}
	m2.Reply <- false
	if got := r.srv.answer(Answer{RequestID: "script-1", Allow: false}); got {
		t.Error("a decided request was answered again")
	}

	// Tool permissions: same rule, reply called once.
	var replies []bool
	var mu sync.Mutex
	r.moon.events <- moon.Event{Moon: "moon-a", Kind: moon.EventPermission, Perm: &provider.Permission{Tool: "Bash", Summary: "ls", Reply: func(ok bool) { mu.Lock(); replies = append(replies, ok); mu.Unlock() }}}
	p1, p2 := next(t, c1.Moons()[0].Events()), next(t, c2.Moons()[0].Events())
	p2.Perm.Reply(false)
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(replies) == 1 })
	p1.Perm.Reply(true)
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(replies) != 1 || replies[0] {
		t.Errorf("permission replies %v", replies)
	}
}

func TestApprovalWaitsForNextClient(t *testing.T) {
	r := newRig(t)
	result := make(chan bool, 1)
	go func() {
		ok, _ := r.ask.Approve(context.Background(), scripts.Request{Moon: "moon-a", Script: moonspec.Script{Name: "lint"}})
		result <- ok
	}()
	time.Sleep(50 * time.Millisecond)
	select {
	case <-result:
		t.Fatal("approved with no client attached")
	default:
	}
	c := r.attach(t)
	m := next(t, c.Approvals().Requests())
	if m.Request.Script.Name != "lint" {
		t.Fatalf("%+v", m)
	}
	m.Reply <- true
	if !next(t, result) {
		t.Error("answer lost")
	}
}

func TestProposalDecidedOnce(t *testing.T) {
	r := newRig(t)
	c := r.attach(t)
	p := store.Proposal{ID: "p1", Status: store.ProposalPending}
	r.bus.Post("#dev", bus.ChannelMsg{From: "moon-a", Kind: bus.KindGroupProposal, Proposal: &p})
	ok := p
	ok.Status = store.ProposalApproved
	if err := c.Channels().Post("#dev", bus.ChannelMsg{From: bus.User, Kind: bus.KindGroupProposal, Proposal: &ok}); err != nil {
		t.Fatal(err)
	}
	no := p
	no.Status = store.ProposalRejected
	if err := c.Channels().Post("#dev", bus.ChannelMsg{From: bus.User, Kind: bus.KindGroupProposal, Proposal: &no}); err == nil || !strings.Contains(err.Error(), "already approved") {
		t.Errorf("second decision: %v", err)
	}
}

// The client tells a connection that ended by itself from a detach.
func TestErrSaysWhyTheConnectionEnded(t *testing.T) {
	r := newRig(t)
	for _, detach := range []bool{false, true} {
		a, b := net.Pipe()
		go r.srv.Serve(r.ctx, a)
		c, err := Dial(b, "x", "h")
		if err != nil {
			t.Fatal(err)
		}
		var want error
		if detach {
			c.Close()
		} else {
			a.Close()
			want = ErrClosed
		}
		select {
		case <-c.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("the connection didn't end")
		}
		if got := c.Err(); got != want {
			t.Errorf("detach %v: %v, want %v", detach, got, want)
		}
	}
}

func TestVersionMismatch(t *testing.T) {
	r := newRig(t)
	a, b := net.Pipe()
	go r.srv.Serve(r.ctx, a)
	c := newConn(b, maxServerLine)
	go c.rw.Write([]byte(`{"v":14,"type":"hello","body":{"client":"x"}}` + "\n"))
	e, err := c.read()
	if err != nil || e.Type != TypeRefused || !strings.Contains(e.Err, "v14, the other v13; upgrade moons on the other side") {
		t.Errorf("%+v %v", e, err)
	}
	// An attach from before the overview (v12) is refused with the version message.
	a, b = net.Pipe()
	go r.srv.Serve(r.ctx, a)
	c = newConn(b, maxServerLine)
	go c.rw.Write([]byte(`{"v":12,"type":"hello","body":{"client":"old"}}` + "\n"))
	e, err = c.read()
	if err != nil || e.Type != TypeRefused || !strings.Contains(e.Err, "v12, the other v13; upgrade moons on this side") {
		t.Errorf("%+v %v", e, err)
	}
}

func TestOversizedClientLineClosesOnlyThatConnection(t *testing.T) {
	r := newRig(t)
	good := r.attach(t)
	a, b := net.Pipe()
	served := make(chan error, 1)
	go func() { served <- r.srv.Serve(r.ctx, a) }()
	bad := newConn(b, maxServerLine)
	go func() {
		_ = bad.send("", TypeHello, Hello{Client: "bad"}, "")
	}()
	if e, err := bad.read(); err != nil || e.Type != TypeWelcome {
		t.Fatalf("welcome: %+v %v", e, err)
	}
	waitFor(t, func() bool { return r.srv.Clients() == 2 })
	go func() {
		line := append([]byte(`{"v":1,"type":"send","body":"`), []byte(strings.Repeat("x", maxClientLine+1))...)
		_, _ = b.Write(append(line, []byte("\"}\n")...))
	}()
	if err := next(t, served); err == nil {
		t.Fatal("oversized line was accepted")
	}
	waitFor(t, func() bool { return r.srv.Clients() == 1 })
	// The other client still works.
	if err := good.Moons()[0].Send(context.Background(), "still here"); err != nil {
		t.Fatalf("other client broken: %v", err)
	}
}

// An answer moves the moon on without an event of its own, so the session says
// so: an attached terminal kept showing "needs an answer" while a long command
// ran.
func TestAnswerMovesTheStateOn(t *testing.T) {
	r := newRig(t)
	c1, c2 := r.attach(t), r.attach(t)
	waitFor(t, func() bool { return r.srv.Clients() == 2 })
	r.moon.state.Store(moon.WaitingApproval)
	r.moon.events <- moon.Event{Moon: "moon-a", Kind: moon.EventPermission, Perm: &provider.Permission{Tool: "Bash", Summary: "sleep 80", Reply: func(bool) { r.moon.state.Store(moon.Running) }}}
	e := next(t, c1.Moons()[0].Events())
	_ = next(t, c2.Moons()[0].Events())
	if s := c2.Moons()[0].State(); s != moon.WaitingApproval {
		t.Fatalf("state %s before the answer", s)
	}
	e.Perm.Reply(true)
	for _, c := range []*Remote{c1, c2} {
		waitFor(t, func() bool { return c.Moons()[0].State() == moon.Running })
		e := next(t, c.Moons()[0].Events())
		for e.Kind == moon.EventWarning { // the other terminal hears who answered
			e = next(t, c.Moons()[0].Events())
		}
		if e.Kind != moon.EventState || e.Tool == nil || e.Tool.Name != "Bash" {
			t.Errorf("event %+v", e)
		}
	}
}

func TestPermissionDroppedWhenCallEnds(t *testing.T) {
	r := newRig(t)
	c := r.attach(t)
	waitFor(t, func() bool { return r.srv.Clients() == 1 })
	done := make(chan struct{})
	r.moon.events <- moon.Event{Moon: "moon-a", Kind: moon.EventPermission, Perm: &provider.Permission{Tool: "Bash", Summary: "ls", Reply: func(bool) {}, Done: done}}
	_ = next(t, c.Moons()[0].Events())
	if n := len(r.srv.snapshot().Approvals); n != 1 {
		t.Fatalf("pending %d", n)
	}
	close(done)
	waitFor(t, func() bool { return len(r.srv.snapshot().Approvals) == 0 })
	if r.srv.answer(Answer{RequestID: "perm-1", Allow: true}) {
		t.Error("an expired prompt was answered")
	}
	// An expired prompt is not reported as another terminal's answer.
	select {
	case e := <-c.Moons()[0].Events():
		t.Errorf("unexpected event %+v", e)
	case <-time.After(100 * time.Millisecond):
	}
}
