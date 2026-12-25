package session

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// terminal runs the app on a session, one message at a time.
type terminal struct {
	*tui.Model
	t    *testing.T
	msgs chan tea.Msg
}

func newTerminal(t *testing.T, ctx context.Context, s Session, ui string) *terminal {
	x := &terminal{t: t, msgs: make(chan tea.Msg, 256),
		Model: tui.New(s.Moons(), append(Options(ctx, s), tui.PlainText(), tui.WithUI(ui, false))...)}
	x.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	x.run(x.Init())
	return x
}

// run starts what Update asked for; the listeners among it wait for ever.
func (x *terminal) run(c tea.Cmd) {
	if c == nil {
		return
	}
	go func() {
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				x.run(c)
			}
		default:
			select {
			case x.msgs <- msg:
			default:
			}
		}
	}()
}

func (x *terminal) screen() string { return ansi.Strip(x.Render()) }

// until handles messages until the screen shows, or stops showing, text.
func (x *terminal) until(text string, shown bool) {
	x.t.Helper()
	deadline := time.After(5 * time.Second)
	for strings.Contains(x.screen(), text) != shown {
		select {
		case msg := <-x.msgs:
			_, c := x.Update(msg)
			x.run(c)
		case <-deadline:
			x.t.Fatalf("%q shown %v:\n%s", text, !shown, x.screen())
		}
	}
}

func (x *terminal) key(codes ...rune) {
	for _, r := range codes {
		k := tea.KeyPressMsg{Code: r}
		if r >= ' ' && r <= '~' {
			k.Text = string(r)
		}
		_, c := x.Update(k)
		x.run(c)
	}
}

func (x *terminal) typed(line string) {
	x.key([]rune(line)...)
	x.key(tea.KeyEnter)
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
	a.until("3 waiting for you", true)
	a.until("steps approved", true)

	a.typed("/ui classic")
	a.until("MOONS", false)
	a.until("Allow Bash?", true)
	a.key(tea.KeyTab, tea.KeyEscape) // to the question and back, with no answer
	a.typed("/ui mission")
	a.until("3 waiting for you", true)

	// Another terminal attaches in the classic view, and the first one goes.
	b := newTerminal(t, r.ctx, r.attach(t), tui.UIClassic)
	b.until("Allow Bash?", true)
	first.Close()
	b.typed("/ui mission")
	b.until("3 waiting for you", true)
	b.until("steps approved", true)
	if len(tool) != 0 || len(script) != 0 {
		t.Fatal("something was answered by switching")
	}

	c := newTerminal(t, r.ctx, r.attach(t), tui.UIMission)
	c.until("3 waiting for you", true)
	b.typed("/ui classic")
	b.key(tea.KeyTab, 'y')
	if !next(t, tool) {
		t.Fatal("the permission wasn't allowed")
	}
	b.typed("/ui mission")
	b.until("2 waiting for you", true)
	time.Sleep(20 * time.Millisecond)
	if len(tool) != 0 {
		t.Error("answered twice")
	}
	c.until("2 waiting for you", true)
	c.key('c')
	c.until("another attached terminal allowed", true)
	c.until("Allow Bash?", false)
}
