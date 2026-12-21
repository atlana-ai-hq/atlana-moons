package budget

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// fake answers from a script and counts the calls that reached it.
type fake struct {
	mu    sync.Mutex
	calls int
	reply func(n int) []provider.Event
	block chan struct{} // when set, a call waits for it (or its cancel)
}

func (f *fake) ID() string                                     { return "fake" }
func (f *fake) Provider() string                               { return "fake" }
func (f *fake) Check(context.Context) (provider.Status, error) { return provider.Status{}, nil }
func (f *fake) PassesMCP() bool                                { return true }
func (f *fake) Stream(ctx context.Context, _ provider.Request) (<-chan provider.Event, error) {
	f.mu.Lock()
	f.calls++
	n := f.calls
	f.mu.Unlock()
	out := make(chan provider.Event, 8)
	go func() {
		defer close(out)
		if f.block != nil {
			select {
			case <-f.block:
			case <-ctx.Done():
				out <- provider.Event{Kind: provider.EventTextDelta, Text: "partial answer"}
				return
			}
		}
		for _, e := range f.reply(n) {
			out <- e
		}
	}()
	return out, nil
}

func (f *fake) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func used(in, out int) []provider.Event {
	return []provider.Event{{Kind: provider.EventTextDelta, Text: "ok"}, {Kind: provider.EventUsage, Usage: &provider.Usage{In: in, Out: out}}, {Kind: provider.EventDone}}
}

func limited() []provider.Event {
	return []provider.Event{{Kind: provider.EventError, Err: &provider.Error{Code: provider.CodeRateLimited, Message: "slow down"}}}
}

func drain(t *testing.T, g *Guard, ctx context.Context) ([]provider.Event, error) {
	t.Helper()
	ch, err := g.Stream(ctx, provider.Request{System: "sys", Messages: []provider.Message{{Role: "user", Text: "hello there"}}})
	if err != nil {
		return nil, err
	}
	var evs []provider.Event
	for e := range ch {
		evs = append(evs, e)
	}
	return evs, nil
}

func code(err error) provider.Code {
	var pe *provider.Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// Each cap refuses the next call before it reaches the provider.
func TestGuardCaps(t *testing.T) {
	ctx := context.Background()
	t.Run("tokens", func(t *testing.T) {
		f := &fake{reply: func(int) []provider.Event { return used(600, 500) }}
		g := &Guard{Inner: f, Ledger: Open(t.TempDir(), Limits{MaxTokens: 1000}, nil)}
		if _, err := drain(t, g, ctx); err != nil {
			t.Fatal(err)
		}
		// The call ran past the cap: it couldn't be stopped, and it counts.
		if s := g.Ledger.Status(); s.Tokens != 1100 || s.Calls != 1 {
			t.Fatalf("%+v", s)
		}
		if _, err := drain(t, g, ctx); code(err) != provider.CodeBudgetExceeded || f.n() != 1 {
			t.Errorf("%v, %d calls", err, f.n())
		}
	})
	t.Run("estimate", func(t *testing.T) {
		f := &fake{reply: func(int) []provider.Event { return used(1, 1) }}
		g := &Guard{Inner: f, Ledger: Open(t.TempDir(), Limits{MaxTokens: 1000}, nil)}
		ch, err := g.Stream(ctx, provider.Request{System: string(make([]byte, 8000))})
		if code(err) != provider.CodeBudgetExceeded || ch != nil || f.n() != 0 {
			t.Errorf("an input past the cap was sent: %v %d", err, f.n())
		}
	})
	t.Run("calls", func(t *testing.T) {
		f := &fake{reply: func(int) []provider.Event { return used(1, 1) }, block: make(chan struct{})}
		g := &Guard{Inner: f, Ledger: Open(t.TempDir(), Limits{MaxCalls: 2}, nil)}
		// Two at once take both; a third, started before they end, doesn't.
		a, err1 := g.Stream(ctx, provider.Request{})
		b, err2 := g.Stream(ctx, provider.Request{})
		_, err3 := g.Stream(ctx, provider.Request{})
		if err1 != nil || err2 != nil || code(err3) != provider.CodeBudgetExceeded || f.n() != 2 {
			t.Fatalf("%v %v %v %d", err1, err2, err3, f.n())
		}
		close(f.block)
		for range a {
		}
		for range b {
		}
		if s := g.Ledger.Status(); s.Calls != 2 || s.Running != 0 {
			t.Errorf("%+v", s)
		}
	})
	t.Run("also", func(t *testing.T) {
		f := &fake{reply: func(int) []provider.Event { return used(1, 1) }}
		goal := errors.New("goal g_1 used its budget")
		g := &Guard{Inner: f, Ledger: Open(t.TempDir(), Limits{}, nil), Also: func(int) error { return goal }}
		if _, err := drain(t, g, ctx); !errors.Is(err, goal) || f.n() != 0 || g.Ledger.Status().Calls != 0 {
			t.Errorf("%v %d", err, f.n())
		}
	})
}

// A call with no usage reported, or cut short, counts as an estimate, and
// the estimate goes on to the caller, labelled.
func TestGuardEstimatesMissingUsage(t *testing.T) {
	f := &fake{reply: func(int) []provider.Event {
		return []provider.Event{{Kind: provider.EventTextDelta, Text: "an answer with no usage"}, {Kind: provider.EventDone}}
	}}
	g := &Guard{Inner: f, Ledger: Open(t.TempDir(), Limits{}, nil)}
	evs, _ := drain(t, g, context.Background())
	last := evs[len(evs)-1]
	if last.Kind != provider.EventUsage || !last.Usage.Estimated || last.Usage.In < 1 || last.Usage.Out < 1 {
		t.Fatalf("%+v", last)
	}
	if s := g.Ledger.Status(); s.Tokens == 0 || s.Estimated != s.Tokens {
		t.Errorf("%+v", s)
	}

	// Cancelled mid-answer: the provider says nothing more, and the guard
	// still counts what the call likely used.
	f2 := &fake{block: make(chan struct{}), reply: func(int) []provider.Event { return nil }}
	g2 := &Guard{Inner: f2, Ledger: Open(t.TempDir(), Limits{}, nil)}
	ctx, cancel := context.WithCancel(context.Background())
	ch, _ := g2.Stream(ctx, provider.Request{Messages: []provider.Message{{Text: "a long question"}}})
	cancel()
	for range ch {
	}
	if s := g2.Ledger.Status(); s.Tokens == 0 || s.Estimated != s.Tokens || s.Calls != 1 {
		t.Errorf("cancelled: %+v", s)
	}

	// Refused before streaming (rate limited): a call, no tokens.
	g3 := &Guard{Inner: &fake{reply: func(int) []provider.Event { return limited() }}, Ledger: Open(t.TempDir(), Limits{}, nil)}
	drain(t, g3, context.Background())
	if s := g3.Ledger.Status(); s.Tokens != 0 || s.Calls != 1 {
		t.Errorf("refused: %+v", s)
	}
}

// Rate limits in a row open the breaker; it stays open across a restart
// until a person resumes, and a reset doesn't close it.
func TestBreaker(t *testing.T) {
	dir := t.TempDir()
	f := &fake{reply: func(n int) []provider.Event {
		if n == 2 {
			return used(1, 1)
		}
		return limited()
	}}
	g := &Guard{Inner: f, Ledger: Open(dir, Limits{Trips: 2}, nil)}
	ctx := context.Background()
	drain(t, g, ctx) // limited
	drain(t, g, ctx) // fine: the count starts again
	drain(t, g, ctx) // limited
	if g.Ledger.Status().Open {
		t.Fatal("opened on calls that weren't in a row")
	}
	drain(t, g, ctx) // limited: two in a row
	if _, err := drain(t, g, ctx); code(err) != provider.CodeCircuitOpen || f.n() != 4 {
		t.Fatalf("%v %d", err, f.n())
	}
	// A restart reads it back open.
	g = &Guard{Inner: f, Ledger: Open(dir, Limits{Trips: 2}, nil)}
	if err := g.Ledger.Reset(); err != nil {
		t.Fatal(err)
	}
	if _, err := drain(t, g, ctx); code(err) != provider.CodeCircuitOpen || f.n() != 4 {
		t.Fatalf("after a restart and a reset: %v %d", err, f.n())
	}
	if err := g.Ledger.Resume(); err != nil {
		t.Fatal(err)
	}
	if err := g.Ledger.Resume(); err == nil {
		t.Error("resumed a closed breaker")
	}
	if _, err := drain(t, g, ctx); err != nil || f.n() != 5 {
		t.Errorf("%v %d", err, f.n())
	}
}

// The counts and a person's raise survive a restart; a file that can't be
// read stops every call until a person resets it, and is never overwritten
// by a call.
func TestLedgerFile(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	l := Open(dir, Limits{MaxTokens: 1000}, func() time.Time { return now })
	c, err := l.Begin(10)
	if err != nil {
		t.Fatal(err)
	}
	c.End(provider.Usage{In: 900, Out: 200}, false)
	c.End(provider.Usage{In: 900, Out: 200}, false) // once only
	if err := l.Check(); code(err) != provider.CodeBudgetExceeded {
		t.Fatalf("%v", err)
	}
	if err := l.Raise(5000, 0); err != nil {
		t.Fatal(err)
	}
	l = Open(dir, Limits{MaxTokens: 1000}, nil)
	if s := l.Status(); s.Tokens != 1100 || s.MaxTokens != 5000 || s.Calls != 1 || !s.Since.Equal(now) {
		t.Fatalf("%+v", s)
	}
	if err := l.Check(); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "budget.json")); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}

	os.WriteFile(filepath.Join(dir, "budget.json"), []byte("{not json"), 0o600)
	l = Open(dir, Limits{}, nil)
	if _, err := l.Begin(1); code(err) != provider.CodeBudgetExceeded {
		t.Fatalf("%v", err)
	}
	if err := l.Raise(1, 1); err == nil {
		t.Error("raised an unreadable budget")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "budget.json")); string(b) != "{not json" {
		t.Error("overwritten")
	}
	if err := l.Reset(); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Begin(1); err != nil {
		t.Errorf("after a reset: %v", err)
	}
}

// The guard keeps the wrapped driver's abilities.
func TestGuardForwards(t *testing.T) {
	g := &Guard{Inner: &fake{}, Ledger: Open(t.TempDir(), Limits{}, nil)}
	if !provider.PassesMCP(g) || g.ID() != "fake" {
		t.Error("abilities lost")
	}
}
