package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/budget"
	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// budgetMember refuses to speak while its moon's budget is used up.
type budgetMember struct {
	name string
	moon *budgetFake
}

func (b *budgetMember) Name() string { return b.name }
func (b *budgetMember) Lead() bool   { return false }
func (b *budgetMember) Ask(_ context.Context, _ string, delta func(string)) (string, provider.Usage, error) {
	if b.moon != nil && b.moon.snap.Limit > 0 && b.moon.snap.Session.Tokens() >= b.moon.snap.Limit {
		return "", provider.Usage{}, &provider.Error{Code: provider.CodeBudgetExceeded, Message: "over"}
	}
	delta(b.name + " talks")
	return b.name + " talks", provider.Usage{In: 10, Out: 2}, nil
}

func TestGroupPausesAtAMoonsBudgetAndBudgetResumes(t *testing.T) {
	fb := &budgetFake{fakeMoon: newFake("moon-b"), snap: budget.Snapshot{Session: budget.Totals{In: 900, Out: 200}, Limit: 1000}}
	by := map[string]group.Member{"moon-a": &budgetMember{name: "moon-a"}, "moon-b": &budgetMember{name: "moon-b", moon: fb}}
	g := &group.Manager{Dir: t.TempDir(), Members: func(n string) (group.Member, bool) { x, ok := by[n]; return x, ok },
		Now: func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }}
	m := model(newFake("moon-a"), fb)
	WithGroups(g, group.Limits{MaxTurns: 4})(m)

	command(m, `/group "naming" @moon-a @moon-b`)
	pump(t, m, g, atLimit)
	out := frame(m)
	if !strings.Contains(out, "moon-b used its token budget") {
		t.Fatalf("no budget pause notice:\n%s", out)
	}

	command(m, "/budget 5000") // typed in the group view: raises moon-b's budget
	if len(fb.raised) != 1 || fb.raised[0] != 5000 {
		t.Fatalf("raised %v, want [5000]", fb.raised)
	}
	pump(t, m, g, func(e group.Event) bool { return atLimit(e) && e.Info.BudgetMoon == "" })
	if info := g.List()[0]; info.Turns != 4 {
		t.Fatalf("group didn't resume to its turn limit: %+v", info)
	}
}

func TestExtendRaisesTheBudgetThatStoppedAGroup(t *testing.T) {
	fb := &budgetFake{fakeMoon: newFake("moon-b"), snap: budget.Snapshot{Session: budget.Totals{In: 900, Out: 200}, Limit: 1000}}
	by := map[string]group.Member{"moon-a": &budgetMember{name: "moon-a"}, "moon-b": &budgetMember{name: "moon-b", moon: fb}}
	g := &group.Manager{Dir: t.TempDir(), Members: func(n string) (group.Member, bool) { x, ok := by[n]; return x, ok },
		Now: func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }}
	m := model(newFake("moon-a"), fb)
	WithGroups(g, group.Limits{MaxTurns: 4})(m)

	command(m, `/group "naming" @moon-a @moon-b`)
	pump(t, m, g, atLimit)
	command(m, "/extend 2")
	// half the limit again on top of what was used: 1100 + 500
	if len(fb.raised) != 1 || fb.raised[0] != 1600 {
		t.Fatalf("raised %v, want [1600]", fb.raised)
	}
	pump(t, m, g, func(e group.Event) bool { return atLimit(e) && e.Info.BudgetMoon == "" })
	if info := g.List()[0]; info.Turns != 6 || info.Limits.MaxTurns != 6 {
		t.Fatalf("extend didn't continue to the raised turn limit: %+v", info)
	}
}
