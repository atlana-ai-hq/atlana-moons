package moon

import (
	"context"
	"errors"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

func budgetMoon(t *testing.T, limit int) (*Moon, *fakeDriver) {
	t.Helper()
	// The usage arrives in the middle of the stream, before the last delta.
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) {
		return []provider.Event{
			{Kind: provider.EventTextDelta, Text: "first half, "},
			{Kind: provider.EventUsage, Usage: &provider.Usage{In: 10, Out: 5}},
			{Kind: provider.EventTextDelta, Text: "second half"},
			{Kind: provider.EventDone},
		}, false
	}}
	s := spec(60000)
	s.Budget.MaxTokensPerSession = limit
	return newMoon(t, s, d, nil), d
}

func calls(d *fakeDriver) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.reqs)
}

// blocked sends text and expects budget_exceeded without a model call.
func blocked(t *testing.T, m *Moon, d *fakeDriver, text string) {
	t.Helper()
	before := calls(d)
	if err := m.Send(context.Background(), text); err != nil {
		t.Fatal(err)
	}
	ev := until(t, m, EventError)
	var pe *provider.Error
	if !errors.As(ev[len(ev)-1].Err, &pe) || pe.Code != provider.CodeBudgetExceeded {
		t.Fatalf("error %v, want budget_exceeded", ev[len(ev)-1].Err)
	}
	waitState(t, m, BudgetExceeded)
	if calls(d) != before {
		t.Fatal("a blocked call reached the provider")
	}
}

func TestBudgetLimitMidStream(t *testing.T) {
	m, d := budgetMoon(t, 12)
	if err := m.Send(context.Background(), "one"); err != nil {
		t.Fatal(err)
	}
	// The limit is crossed by the usage in the middle; the stream still finishes.
	ev := until(t, m, EventTurnDone)
	if got := ev[len(ev)-1].Text; got != "first half, second half" {
		t.Errorf("reply cut: %q", got)
	}
	waitState(t, m, Idle)
	if s := m.Budget(); s.Session.Tokens() != 15 || !s.Exceeded() {
		t.Errorf("meter %+v", s)
	}
	blocked(t, m, d, "two")
}

func TestBudgetRaiseResumes(t *testing.T) {
	m, d := budgetMoon(t, 12)
	m.Send(context.Background(), "one")
	until(t, m, EventTurnDone)
	waitState(t, m, Idle)
	blocked(t, m, d, "two")

	if err := m.RaiseBudget(context.Background(), 10); !errors.Is(err, ErrBudgetNotRaised) {
		t.Errorf("a limit below the used tokens: %v", err)
	}
	if err := m.RaiseBudget(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	// The blocked input is sent again.
	until(t, m, EventTurnDone)
	waitState(t, m, Idle)
	if calls(d) != 2 {
		t.Fatalf("calls %d", calls(d))
	}
	msgs := d.reqs[1].Messages
	if msgs[len(msgs)-1].Text != "two" {
		t.Errorf("resumed with %q", msgs[len(msgs)-1].Text)
	}
	if s := m.Budget(); s.Limit != 100 || s.Session.Tokens() != 30 {
		t.Errorf("meter %+v", s)
	}
}

func TestBudgetEnd(t *testing.T) {
	m, d := budgetMoon(t, 12)
	m.Send(context.Background(), "one")
	until(t, m, EventTurnDone)
	waitState(t, m, Idle)
	blocked(t, m, d, "two")

	m.EndBudget()
	until(t, m, EventState)
	if m.State() != BudgetExceeded {
		t.Fatalf("state %s", m.State())
	}
	blocked(t, m, d, "three")
	// Raising later resumes with the input blocked after the end only.
	m.EndBudget()
	until(t, m, EventState)
	if err := m.RaiseBudget(context.Background(), 1000); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, Idle)
	if calls(d) != 1 {
		t.Errorf("an ended input was sent: %d calls", calls(d))
	}
}

// A task's total budget (deterministic-first US-4) counts every session:
// once used, no call is made, even after a restart; a person's raise lifts
// it and is kept.
func TestTotalBudget(t *testing.T) {
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) {
		return []provider.Event{{Kind: provider.EventTextDelta, Text: "done"}, {Kind: provider.EventUsage, Usage: &provider.Usage{In: 700, Out: 400}}, {Kind: provider.EventDone}}, false
	}}
	st := store.New(t.TempDir())
	open := func(total int) *Moon {
		m, err := New(Config{Spec: spec(60000), Driver: d, Store: st, TotalBudget: total})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := open(1000)
	m.Send(context.Background(), "one")
	until(t, m, EventTurnDone)
	waitState(t, m, Idle)
	blocked(t, m, d, "two")
	if s := m.Budget(); !s.OverTotal() || s.Exceeded() {
		t.Fatalf("%+v", s)
	}

	m = open(1000) // a restart: the tokens are in state.json
	blocked(t, m, d, "three")
	if err := m.RaiseBudget(context.Background(), 1000); !errors.Is(err, ErrBudgetNotRaised) {
		t.Fatalf("%v", err)
	}
	if err := m.RaiseBudget(context.Background(), 5000); err != nil {
		t.Fatal(err)
	}
	until(t, m, EventTurnDone) // "three" was sent
	waitState(t, m, Idle)
	if calls(d) != 2 {
		t.Fatalf("%d calls", calls(d))
	}
	if m = open(1000); m.Budget().Total != 5000 {
		t.Errorf("the raise wasn't kept: %+v", m.Budget())
	}

	// An input that alone would pass what is left isn't sent.
	big := &fakeDriver{reply: d.reply}
	m2, _ := New(Config{Spec: spec(60000), Driver: big, Store: store.New(t.TempDir()), TotalBudget: 1000})
	m2.Send(context.Background(), string(make([]byte, 8000)))
	until(t, m2, EventError)
	if calls(big) != 0 {
		t.Error("an input past the task's budget was sent")
	}
}
