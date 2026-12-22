package group

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// fake replies from a script; past its end it repeats the last reply.
type fake struct {
	name    string
	lead    bool
	replies []string
	fail    bool
	block   bool // waits for ctx to end

	mu      sync.Mutex
	prompts []string
}

func (f *fake) Name() string { return f.name }
func (f *fake) Lead() bool   { return f.lead }
func (f *fake) Ask(ctx context.Context, prompt string, delta func(string)) (string, provider.Usage, error) {
	f.mu.Lock()
	f.prompts = append(f.prompts, prompt)
	n := len(f.prompts)
	f.mu.Unlock()
	if f.block {
		<-ctx.Done()
		return "", provider.Usage{}, ctx.Err()
	}
	if f.fail {
		return "", provider.Usage{}, errors.New("provider down")
	}
	r := "my turn"
	if len(f.replies) > 0 {
		r = f.replies[min(n, len(f.replies))-1]
	}
	delta(r)
	return r, provider.Usage{In: 10, Out: 5, Cached: 3}, nil
}

func manager(t *testing.T, dir string, members ...*fake) *Manager {
	t.Helper()
	by := map[string]Member{}
	for _, f := range members {
		by[f.name] = f
	}
	m := &Manager{Dir: dir, Members: func(n string) (Member, bool) { m, ok := by[n]; return m, ok }}
	t.Cleanup(m.Stop) // before dir is removed: a loop may still be saving
	return m
}

// waitStatus waits until the group leaves the running state.
func waitDone(t *testing.T, m *Manager, id string) Info {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, _ := m.Get(id)
		if (info.Status != Open || info.Paused) && savedAs(m, id, info.Status) {
			return info
		}
		if time.Now().After(deadline) {
			t.Fatalf("group still running: %+v", info)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// savedAs reports whether group.json already records status and no save is
// half-written: the run loop sets the status, then saves after unlocking.
func savedAs(m *Manager, id string, status Status) bool {
	dir := filepath.Join(m.Dir, "groups", id)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if strings.Contains(e.Name(), ".tmp") {
			return false
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "group.json"))
	return err == nil && strings.Contains(string(b), `"status": "`+string(status)+`"`)
}

func names(ts []Turn) string {
	var s []string
	for _, t := range ts {
		s = append(s, t.From)
	}
	return strings.Join(s, ",")
}

func TestRoundRobinAndTurnLimit(t *testing.T) {
	a, b := &fake{name: "a"}, &fake{name: "b"}
	m := manager(t, t.TempDir(), a, b)
	info, err := m.Open(context.Background(), Spec{Topic: "naming", Members: []string{"a", "b"}, Limits: Limits{MaxTurns: 4}})
	if err != nil {
		t.Fatal(err)
	}
	got := waitDone(t, m, info.ID)
	if !got.AtLimit || got.Status != Open || got.Turns != 4 {
		t.Fatalf("want open at limit after 4 turns: %+v", got)
	}
	if n := names(m.Transcript(info.ID)); n != "a,b,a,b" {
		t.Errorf("turns %s", n)
	}
	if !strings.Contains(b.prompts[0], `from="a"`) || !strings.Contains(a.prompts[0], "Topic: naming") {
		t.Errorf("prompts miss the topic or the earlier turn: %q / %q", a.prompts[0], b.prompts[0])
	}
	if got.Usage.In != 40 || got.Usage.Cached != 12 {
		t.Errorf("usage %+v", got.Usage)
	}

	// Extend resumes it for two more turns.
	if err := m.Extend(context.Background(), info.ID, 2, 0); err != nil {
		t.Fatal(err)
	}
	got = waitDone(t, m, info.ID)
	if got.Turns != 6 || !got.AtLimit {
		t.Errorf("after extend: %+v", got)
	}
	if err := m.Close(info.ID, ReasonUser); err != nil {
		t.Fatal(err)
	}
	got, _ = m.Get(info.ID)
	if got.Status != Closed || got.CloseReason != ReasonUser || got.ClosedAt == nil {
		t.Errorf("after close: %+v", got)
	}
}

func TestTokenLimit(t *testing.T) {
	m := manager(t, t.TempDir(), &fake{name: "a"}, &fake{name: "b"})
	info, _ := m.Open(context.Background(), Spec{Topic: "x", Members: []string{"a", "b"}, Limits: Limits{MaxTokens: 30}})
	got := waitDone(t, m, info.ID)
	if !got.AtLimit || got.Turns != 2 {
		t.Errorf("want stop after 30 tokens (2 turns): %+v", got)
	}
}

func TestResolvedNeedsEveryoneOrALead(t *testing.T) {
	a := &fake{name: "a", replies: []string{"use X\nRESOLVED: use X"}}
	b := &fake{name: "b", replies: []string{"no, Y", "fine\n**RESOLVED: use X**"}}
	m := manager(t, t.TempDir(), a, b)
	info, _ := m.Open(context.Background(), Spec{Topic: "x", Members: []string{"a", "b"}, Limits: Limits{MaxTurns: 10}})
	got := waitDone(t, m, info.ID)
	// a agrees (1), b disagrees (2), a agrees (3), b agrees (4): closed.
	if got.Status != Closed || got.CloseReason != ReasonResolved || got.Turns != 4 || got.Resolution != "use X" {
		t.Errorf("want resolved after 4 turns: %+v", got)
	}

	lead := &fake{name: "lead", lead: true, replies: []string{"RESOLVED: ship it"}}
	m = manager(t, t.TempDir(), lead, &fake{name: "c"})
	info, _ = m.Open(context.Background(), Spec{Topic: "x", Members: []string{"lead", "c"}})
	got = waitDone(t, m, info.ID)
	if got.CloseReason != ReasonResolved || got.Turns != 1 {
		t.Errorf("a lead closes alone: %+v", got)
	}
}

func TestFailures(t *testing.T) {
	// One failing member doesn't stop the group.
	m := manager(t, t.TempDir(), &fake{name: "a", fail: true}, &fake{name: "b"})
	info, _ := m.Open(context.Background(), Spec{Topic: "x", Members: []string{"a", "b"}, Limits: Limits{MaxTurns: 4}})
	got := waitDone(t, m, info.ID)
	if got.Status != Open || !got.AtLimit {
		t.Errorf("one failing member: %+v", got)
	}
	if tr := m.Transcript(info.ID); tr[0].Error == "" || tr[1].Error != "" {
		t.Errorf("transcript errors: %+v", tr)
	}
	// Everyone failing in a row fails the group.
	m = manager(t, t.TempDir(), &fake{name: "a", fail: true}, &fake{name: "b", fail: true})
	info, _ = m.Open(context.Background(), Spec{Topic: "x", Members: []string{"a", "b"}, Limits: Limits{MaxTurns: 10}})
	got = waitDone(t, m, info.ID)
	if got.Status != Failed || got.CloseReason != ReasonFailed || got.Turns != 2 {
		t.Errorf("all failing: %+v", got)
	}
}

func TestCloseDuringATurn(t *testing.T) {
	m := manager(t, t.TempDir(), &fake{name: "a", block: true}, &fake{name: "b"})
	info, _ := m.Open(context.Background(), Spec{Topic: "x", Members: []string{"a", "b"}})
	time.Sleep(20 * time.Millisecond)
	if err := m.Close(info.ID, ReasonUser); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Get(info.ID)
	if got.Status != Closed || got.Turns != 0 {
		t.Errorf("%+v", got)
	}
	if err := m.Close(info.ID, ReasonUser); !errors.Is(err, ErrNotOpen) {
		t.Errorf("second close: %v", err)
	}
}

func TestOpenErrors(t *testing.T) {
	m := manager(t, t.TempDir(), &fake{name: "a"}, &fake{name: "b"})
	ctx := context.Background()
	if _, err := m.Open(ctx, Spec{Topic: " ", Members: []string{"a", "b"}}); !errors.Is(err, ErrNoTopic) {
		t.Errorf("no topic: %v", err)
	}
	if _, err := m.Open(ctx, Spec{Topic: "x", Members: []string{"a", "a"}}); !errors.Is(err, ErrFewMembers) {
		t.Errorf("one member: %v", err)
	}
	if _, err := m.Open(ctx, Spec{Topic: "x", Members: []string{"a", "z"}}); !errors.Is(err, ErrUnknownMoon) {
		t.Errorf("unknown moon: %v", err)
	}
}

func TestRestartPausesOpenGroups(t *testing.T) {
	dir := t.TempDir()
	a, b := &fake{name: "a", block: true}, &fake{name: "b"}
	m := manager(t, dir, a, b)
	open, _ := m.Open(context.Background(), Spec{Topic: "left open", Members: []string{"a", "b"}, Limits: Limits{MaxTurns: 3}})
	time.Sleep(20 * time.Millisecond) // the app dies here, mid-turn

	m2 := manager(t, dir, &fake{name: "a"}, &fake{name: "b"})
	if err := m2.Load(); err != nil {
		t.Fatal(err)
	}
	got, ok := m2.Get(open.ID)
	if !ok || got.Status != Open || !got.Paused {
		t.Fatalf("want open (paused): %+v", got)
	}
	if err := m2.Resume(context.Background(), open.ID); err != nil {
		t.Fatal(err)
	}
	got = waitDone(t, m2, open.ID)
	if got.Turns != 3 || !got.AtLimit {
		t.Errorf("resumed group: %+v", got)
	}
	if n := names(m2.Transcript(open.ID)); n != "a,b,a" {
		t.Errorf("transcript after restart: %s", n)
	}
}

// Members on different providers: the group only sees Member, and
// DriverMember adapts any provider.Driver.
type scripted struct{ id, reply string }

func (s scripted) ID() string       { return s.id }
func (s scripted) Provider() string { return s.id }
func (s scripted) Check(context.Context) (provider.Status, error) {
	return provider.Status{}, nil
}
func (s scripted) Stream(_ context.Context, req provider.Request) (<-chan provider.Event, error) {
	ch := make(chan provider.Event, 3)
	ch <- provider.Event{Kind: provider.EventTextDelta, Text: s.reply}
	ch <- provider.Event{Kind: provider.EventDone, Usage: &provider.Usage{In: len(req.Messages[0].Text) / 4, Out: 3}}
	close(ch)
	return ch, nil
}

func TestMixedProviders(t *testing.T) {
	by := map[string]Member{
		"c": DriverMember{Spec: moonspec.Moon{Name: "c", Provider: "claude"}, Driver: scripted{"claude-cli", "claude says hi"}},
		"g": DriverMember{Spec: moonspec.Moon{Name: "g", Provider: "grok"}, Driver: scripted{"grok-cli", "grok agrees\nRESOLVED: hi"}},
	}
	m := &Manager{Dir: t.TempDir(), Members: func(n string) (Member, bool) { x, ok := by[n]; return x, ok }}
	t.Cleanup(m.Stop)
	info, err := m.Open(context.Background(), Spec{Topic: "greeting", Members: []string{"c", "g"}, Limits: Limits{MaxTurns: 4}})
	if err != nil {
		t.Fatal(err)
	}
	got := waitDone(t, m, info.ID)
	tr := m.Transcript(info.ID)
	if len(tr) < 2 || tr[0].Text != "claude says hi" || tr[1].From != "g" || got.Usage.Out == 0 {
		t.Errorf("mixed providers: %+v %+v", got, tr)
	}
}
