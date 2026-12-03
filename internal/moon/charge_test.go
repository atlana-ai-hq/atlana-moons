package moon

import (
	"context"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// US-13: tokens spent outside the moon's own turns count against its budget.
func TestChargeCountsAgainstTheBudget(t *testing.T) {
	m, _ := budgetMoon(t, 100)
	if err := m.CheckBudget(); err != nil {
		t.Fatal(err)
	}
	m.Charge(provider.Usage{In: 80, Out: 30})
	if got := m.Budget().Session.Tokens(); got != 110 {
		t.Fatalf("session tokens %d, want 110", got)
	}
	if u := m.Usage(); u.In != 80 || u.Out != 30 {
		t.Fatalf("moon usage %+v", u)
	}
	if err := m.CheckBudget(); !isBudget(err) {
		t.Fatalf("CheckBudget = %v, want budget_exceeded", err)
	}
	if err := m.RaiseBudget(context.Background(), 200); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckBudget(); err != nil {
		t.Fatalf("after raise: %v", err)
	}
}

func TestChannelContextUsageCountsAgainstTheBudget(t *testing.T) {
	d, _ := budgetMoon(t, 0)
	drv := d.drv.(*fakeDriver)
	s := spec(60000)
	s.Budget.MaxTokensPerSession = 1000
	m, err := New(Config{Spec: s, Driver: drv, Store: store.New(t.TempDir()),
		Context: func(context.Context, string) (TurnContext, error) {
			return TurnContext{System: "\nchannel summary", Usage: provider.Usage{In: 300, Out: 40}}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	until(t, m, EventTurnDone)
	if got := m.Budget().Session.Tokens(); got < 340 {
		t.Fatalf("session tokens %d: the channel summary refresh wasn't metered", got)
	}
}
