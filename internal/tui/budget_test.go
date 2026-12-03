package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/budget"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
)

// budgetFake is a fakeMoon with a budget.
type budgetFake struct {
	*fakeMoon
	snap   budget.Snapshot
	raised []int
	ended  int
}

func (b *budgetFake) Budget() budget.Snapshot { return b.snap }
func (b *budgetFake) RaiseBudget(_ context.Context, n int) error {
	b.raised = append(b.raised, n)
	b.snap.Limit = n
	b.setState(moon.Idle)
	return nil
}
func (b *budgetFake) EndBudget() { b.ended++ }

func TestBudgetMeterAndCommand(t *testing.T) {
	f := &budgetFake{fakeMoon: newFake("moon-a"), snap: budget.Snapshot{Session: budget.Totals{In: 900, Out: 200}, Limit: 1000}}
	m := model(f)
	if !strings.Contains(frame(m), "budget 1100 / 1000") {
		t.Fatalf("no meter:\n%s", frame(m))
	}

	f.setState(moon.BudgetExceeded)
	m.Update(MoonEventMsg{Event: moon.Event{Moon: "moon-a", Kind: moon.EventState, State: moon.BudgetExceeded}})
	if !strings.Contains(frame(m), "Budget reached") {
		t.Fatalf("no raise/end prompt:\n%s", frame(m))
	}

	m.ta.SetValue("/budget lots")
	m.Update(press("enter"))
	if len(f.raised) != 0 || !strings.Contains(frame(m), "usage: /budget") {
		t.Errorf("bad input accepted:\n%s", frame(m))
	}
	m.ta.SetValue("/budget") // the amount is asked for (US-12); Esc cancels
	m.Update(press("enter"))
	if !strings.Contains(frame(m), "/budget · tokens, or end") {
		t.Errorf("missing amount not asked:\n%s", frame(m))
	}
	m.Update(press("esc"))
	if len(f.raised) != 0 || m.pal.asking != nil {
		t.Errorf("cancel: raised %v, asking %v", f.raised, m.pal.asking)
	}

	m.ta.SetValue("/budget 5000")
	m.Update(press("enter"))
	if len(f.raised) != 1 || f.raised[0] != 5000 || m.ta.Value() != "" {
		t.Errorf("raised %v, prompt %q", f.raised, m.ta.Value())
	}
	if !strings.Contains(frame(m), "budget 1100 / 5000") {
		t.Errorf("meter didn't update:\n%s", frame(m))
	}

	m.ta.SetValue("/budget end")
	m.Update(press("enter"))
	if f.ended != 1 {
		t.Errorf("end not called")
	}
	if len(f.sent) != 0 {
		t.Errorf("slash commands reached the moon: %v", f.sent)
	}
}
