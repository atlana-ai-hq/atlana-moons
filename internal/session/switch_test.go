package session

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui/tuitest"
)

func newTerminal(t *testing.T, ctx context.Context, s Session, ui string) *tuitest.Terminal {
	return tuitest.New(t, s.Moons(), ui, Options(ctx, s)...)
}

// Mission-control US-5: what waits stays when an attached terminal changes
// view, detaches or attaches in the other view, and an answer given in one
// view reaches the moon once and leaves both terminals.
func TestAttachedSwitchingKeepsWhatWaits(t *testing.T) {
	r, _ := overviewRig(t)
	r.srv.Sess.Goals = &fakeGoals{name: "moon-a", plans: []tui.GoalAsk{{ID: "ap_1", Goal: "g_1", Kind: tui.AskPlan, Moon: "moon-a", Steps: []tui.PlanStep{{N: 1, Title: "Write it", Template: "moon-a"}}}}, updates: make(chan tui.GoalAsk)}
	r.srv.Start(r.ctx)
	script := make(chan bool, 1)
	go func() {
		ok, _ := r.ask.Approve(context.Background(), scripts.Request{Moon: "moon-a", Script: moonspec.Script{Name: "lint", Run: "sh lint.sh"}})
		script <- ok
	}()
	tool := make(chan bool, 4)

	first := r.attach(t)
	a := newTerminal(t, r.ctx, first, tui.UIMission)
	r.moon.events <- moon.Event{Moon: "moon-a", Kind: moon.EventPermission, Perm: &provider.Permission{Tool: "Bash", Summary: "make deploy", Reply: func(ok bool) { tool <- ok }}}
	a.Shows("3 waiting for you")
	a.Shows("steps approved")

	a.Type("/ui classic")
	a.Hides("MOONS")
	a.Shows("Allow Bash?")
	a.Key(tea.KeyTab, tea.KeyEscape) // to the question and back, with no answer
	a.Type("/ui mission")
	a.Shows("3 waiting for you")

	// Another terminal attaches in the classic view, and the first one goes.
	b := newTerminal(t, r.ctx, r.attach(t), tui.UIClassic)
	b.Shows("Allow Bash?")
	first.Close()
	b.Type("/ui mission")
	b.Shows("3 waiting for you")
	b.Shows("steps approved")
	if len(tool) != 0 || len(script) != 0 {
		t.Fatal("something was answered by switching")
	}

	c := newTerminal(t, r.ctx, r.attach(t), tui.UIMission)
	c.Shows("3 waiting for you")
	b.Type("/ui classic")
	b.Key(tea.KeyTab, 'y')
	if !next(t, tool) {
		t.Fatal("the permission wasn't allowed")
	}
	b.Type("/ui mission")
	b.Shows("2 waiting for you")
	time.Sleep(20 * time.Millisecond)
	if len(tool) != 0 {
		t.Error("answered twice")
	}
	c.Shows("2 waiting for you")
	c.Key('c')
	c.Shows("another attached terminal allowed")
	c.Hides("Allow Bash?")
}
