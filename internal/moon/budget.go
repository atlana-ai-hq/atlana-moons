package moon

import (
	"context"
	"errors"

	"github.com/atlana-ai-hq/atlana-moons/internal/budget"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// ErrBudgetNotRaised means a new limit is still at or below what the session used.
var ErrBudgetNotRaised = i18n.Sentinel("the new budget must be above the tokens already used")

func isBudget(err error) bool {
	var pe *provider.Error
	return errors.As(err, &pe) && pe.Code == provider.CodeBudgetExceeded
}

// Budget reads the moon's token meter.
func (m *Moon) Budget() budget.Snapshot { return m.meter.Snapshot() }

// blockOnBudget keeps text for later, reports budget_exceeded and stops the moon.
func (m *Moon) blockOnBudget(text string, err error) {
	if err == nil {
		err = m.meter.Check()
	}
	if err == nil {
		err = &provider.Error{Code: provider.CodeBudgetExceeded, Message: i18n.T("the budget was ended")}
	}
	m.mu.Lock()
	m.blocked = text
	m.state = BudgetExceeded
	m.mu.Unlock()
	m.emit(Event{Kind: EventError, Err: err})
	m.emit(Event{Kind: EventState, State: BudgetExceeded})
}

// RaiseBudget sets the session limit to n tokens (0 = unlimited). If the moon
// was stopped by its budget it resumes: it goes back to idle and sends the
// input that was blocked, if any.
func (m *Moon) RaiseBudget(ctx context.Context, n int) error {
	s := m.meter.Snapshot()
	switch {
	case s.OverTotal() && !s.Exceeded():
		// A task's own budget stopped it (deterministic-first US-4): the
		// raise is to that, and kept for after a restart.
		if n > 0 && n <= s.Moon.Tokens() {
			return ErrBudgetNotRaised
		}
		m.meter.SetTotal(n)
		m.mu.Lock()
		m.totalRaise = n
		if n == 0 {
			m.totalRaise = -1 // none, also after a restart
		}
		m.mu.Unlock()
		m.saveState()
	case n > 0 && n <= s.Session.Tokens():
		return ErrBudgetNotRaised
	default:
		m.meter.SetLimit(n)
	}
	m.mu.Lock()
	if m.state != BudgetExceeded {
		m.mu.Unlock()
		return nil
	}
	m.state = Idle
	pending := m.blocked
	m.blocked = ""
	m.mu.Unlock()
	m.emit(Event{Kind: EventState, State: Idle})
	if pending != "" {
		return m.Send(ctx, pending)
	}
	return nil
}

// EndBudget ends the session at its budget: the blocked input is dropped and
// the moon stays stopped until the budget is raised.
func (m *Moon) EndBudget() {
	m.mu.Lock()
	m.blocked = ""
	m.state = BudgetExceeded
	m.mu.Unlock()
	m.record(store.RoleSystem, "session ended at the budget", nil)
	m.emit(Event{Kind: EventState, State: BudgetExceeded})
}

// CheckBudget returns a budget_exceeded error when the moon must not make
// another model call, or that it is paused (US-28). Work done outside the moon's own turns (group turns,
// US-13) checks it first.
func (m *Moon) CheckBudget() error {
	if err := m.paused(); err != nil {
		return err
	}
	if err := m.meter.Check(); err != nil {
		return err
	}
	m.mu.Lock()
	ended := m.state == BudgetExceeded
	m.mu.Unlock()
	if ended {
		return &provider.Error{Code: provider.CodeBudgetExceeded, Message: i18n.T("the budget was ended")}
	}
	return nil
}

// Charge counts tokens used for the moon outside its own turns (a group turn
// or a group summary, US-13) in its totals and its budget.
func (m *Moon) Charge(u provider.Usage) {
	if u.In == 0 && u.Out == 0 && u.CostUSD == 0 {
		return
	}
	m.mu.Lock()
	m.usage.In += u.In
	m.usage.Out += u.Out
	m.usage.CostUSD += u.CostUSD
	m.mu.Unlock()
	m.meter.Add(u)
	m.watchTokens(u.In + u.Out)
	m.saveState()
}
