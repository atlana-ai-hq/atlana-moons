package tui

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"strconv"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/budget"
	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
)

// Budgeter answers /budget project (deterministic-first US-4): the
// project's budget, for a person. The app's Delegator implements it.
type Budgeter interface {
	Budget(ctx context.Context, args []string) (string, error)
}

// budgeter is implemented by moons with a token budget (*moon.Moon does).
type budgeter interface {
	Budget() budget.Snapshot
	RaiseBudget(ctx context.Context, n int) error
	EndBudget()
}

// budgetMeter is the status bar's "budget used / limit", or "" without a limit.
func budgetMeter(mo Moon) string {
	b, ok := mo.(budgeter)
	if !ok {
		return ""
	}
	s := b.Budget()
	if s.Limit <= 0 {
		return ""
	}
	return " · " + i18n.Sprintf("budget %d / %d", s.Session.Tokens(), s.Limit)
}

// budgetPrompt is shown when a moon stops at its budget.
func budgetPrompt(mo Moon) string {
	used, limit := 0, 0
	if b, ok := mo.(budgeter); ok {
		s := b.Budget()
		used, limit = s.Session.Tokens(), s.Limit
		if s.OverTotal() && !s.Exceeded() {
			return i18n.Sprintf("The task's budget is used (%d / %d tokens). Type /budget <n> to raise it and resume, or /budget end to stop here.", s.Moon.Tokens(), s.Total)
		}
	}
	return i18n.Sprintf("Budget reached (%d / %d tokens). Type /budget <n> to raise it and resume, or /budget end to stop here.", used, limit)
}

func init() {
	registerCommand("budget", "/budget <tokens>|end | project [status|raise <tokens> [calls]|reset|resume]", func(m *Model, args []string) error {
		if len(args) > 0 && args[0] == "project" {
			b, ok := m.tasks.(Budgeter)
			if m.tasks == nil || !ok {
				return i18n.New("budgets aren't available in this session")
			}
			from := m.currentName()
			m.after = append(m.after, func() tea.Msg {
				text, err := b.Budget(context.Background(), args[1:])
				return taskDoneMsg{from: from, err: err, text: text}
			})
			return nil
		}
		mo := m.current()
		if mo == nil && m.grp != nil { // in a group stopped at a moon's budget, raise that moon's (US-13)
			if id, ok := m.currentGroup(); ok {
				if info, _ := m.grp.Get(id); info.BudgetMoon != "" {
					mo = m.byName(info.BudgetMoon)
				}
			}
		}
		if mo == nil {
			return i18n.New("no moon selected")
		}
		m.budgetCommand(mo, strings.Join(append([]string{"/budget"}, args...), " "))
		return nil
	})
}

// budgetCommand handles `/budget <n>` and `/budget end`. It is parsed here,
// on its own, so it doesn't depend on a slash command framework; ok is false
// for any other input.
func (m *Model) budgetCommand(mo Moon, text string) bool {
	f := strings.Fields(text)
	if len(f) == 0 || f[0] != "/budget" {
		return false
	}
	b, ok := mo.(budgeter)
	if !ok {
		m.note(mo.Name(), roleError, i18n.T("this moon has no budget"))
		return true
	}
	if len(f) != 2 {
		m.note(mo.Name(), roleError, i18n.T("usage: /budget <tokens> or /budget end"))
		return true
	}
	if f[1] == "end" {
		b.EndBudget()
		m.note(mo.Name(), roleNote, i18n.T("session ended at its budget; /budget <n> resumes it"))
		return true
	}
	n, err := strconv.Atoi(strings.ReplaceAll(f[1], "_", ""))
	if err != nil || n < 0 {
		m.note(mo.Name(), roleError, i18n.T("usage: /budget <tokens> or /budget end"))
		return true
	}
	if err := b.RaiseBudget(m.ctx, n); err != nil {
		m.note(mo.Name(), roleError, err.Error())
		return true
	}
	m.note(mo.Name(), roleNote, i18n.Sprintf("budget set to %d tokens", n))
	m.resumeBudgetGroups(mo.Name())
	return true
}

// resumeBudgetGroups resumes the groups that stopped at this moon's budget
// (US-13), now that it was raised.
func (m *Model) resumeBudgetGroups(name string) {
	if m.grp == nil {
		return
	}
	for _, info := range m.grp.List() {
		if info.Status == group.Open && info.AtLimit && info.BudgetMoon == name {
			if err := m.grp.Resume(m.ctx, info.ID); err != nil {
				m.note(name, roleError, err.Error())
			}
		}
	}
}

// raiseForGroup gives the moon whose budget stopped a group half its limit
// again, so /extend can continue the group (US-13).
func (m *Model) raiseForGroup(name string) error {
	b, ok := m.byName(name).(budgeter)
	if !ok {
		return nil
	}
	s := b.Budget()
	if s.Limit <= 0 {
		return nil
	}
	return b.RaiseBudget(m.ctx, s.Session.Tokens()+max(s.Limit/2, 1))
}

// onBudgetState adds the raise/end prompt when a moon stops at its budget.
func (m *Model) onBudgetState(c *chat, e moon.Event) {
	if e.Kind != moon.EventState || e.State != moon.BudgetExceeded {
		return
	}
	if mo := m.byName(e.Moon); mo != nil {
		c.entries = append(c.entries, entry{role: roleNote, text: budgetPrompt(mo)})
	}
}
