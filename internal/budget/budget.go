// Package budget counts a moon's tokens and enforces its per-session limit.
//
// Totals come from the provider's Usage events. Check runs before each model
// call: a stream already running is never cut, so a session can end a little
// over its limit; the next call is then refused with budget_exceeded.
package budget

import (
	"sync"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Totals are tokens in and out, plus the cost when the provider reports it.
type Totals struct {
	In      int
	Out     int
	CostUSD float64
}

// Tokens is In + Out, the number the budget counts.
func (t Totals) Tokens() int { return t.In + t.Out }

func (t *Totals) add(u provider.Usage) {
	t.In += u.In
	t.Out += u.Out
	t.CostUSD += u.CostUSD
}

// Snapshot is a meter reading.
type Snapshot struct {
	Moon    Totals // everything the moon has used, including earlier sessions
	Session Totals // since this session started; the limit applies here
	Limit   int    // 0 = unlimited
	// Total caps Moon, over every session: a task's budget
	// (deterministic-first US-4). 0 = none.
	Total int
}

// Exceeded reports whether the session has reached its limit.
func (s Snapshot) Exceeded() bool { return s.Limit > 0 && s.Session.Tokens() >= s.Limit }

// OverTotal reports whether the moon used all of its total budget.
func (s Snapshot) OverTotal() bool { return s.Total > 0 && s.Moon.Tokens() >= s.Total }

// Meter keeps the totals of one moon. It is safe for concurrent use.
type Meter struct {
	mu   sync.Mutex
	snap Snapshot
}

// New returns a meter with a session limit (0 = unlimited) and the moon's
// totals from earlier sessions.
func New(limit int, prior Totals) *Meter {
	return &Meter{snap: Snapshot{Moon: prior, Limit: limit}}
}

// Add counts one Usage event.
func (m *Meter) Add(u provider.Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snap.Moon.add(u)
	m.snap.Session.add(u)
}

// Check returns a budget_exceeded *provider.Error when the next call must not run.
func (m *Meter) Check() error { return m.Preflight(0) }

// Preflight is Check for a call whose input is about est tokens. The
// total budget refuses it when that input alone would pass it; the session
// limit, as before, only once it is reached. What the call answers can't
// be known before; it is counted after.
func (m *Meter) Preflight(est int) error {
	s := m.Snapshot()
	switch {
	case s.Exceeded():
		return &provider.Error{
			Code:    provider.CodeBudgetExceeded,
			Message: i18n.Sprintf("the session used %d of its %d tokens", s.Session.Tokens(), s.Limit),
		}
	case s.Total > 0 && (s.OverTotal() || s.Moon.Tokens()+est > s.Total):
		return &provider.Error{
			Code:    provider.CodeBudgetExceeded,
			Message: i18n.Sprintf("the task used %d of its %d tokens", s.Moon.Tokens(), s.Total),
		}
	}
	return nil
}

// SetTotal sets the cap over every session (0 = none).
func (m *Meter) SetTotal(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snap.Total = n
}

// SetLimit changes the session limit (0 = unlimited).
func (m *Meter) SetLimit(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snap.Limit = n
}

// Snapshot reads the meter.
func (m *Meter) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snap
}
