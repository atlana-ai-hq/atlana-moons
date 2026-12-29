package session

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// Local and attached terminals draw the same goals from the same records.
func TestOverviewReachesBothViews(t *testing.T) {
	r, _ := overviewRig(t)
	for name, s := range map[string]Session{"local": r.srv.Sess, "attached": r.attach(t)} {
		m := tui.New(s.Moons(), append(Options(r.ctx, s), tui.PlainText(), tui.WithUI(tui.UIMission, false))...)
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		msgs := make(chan tea.Msg, 64)
		var run func(tea.Cmd)
		run = func(c tea.Cmd) { // the listeners wait for ever; the poll answers
			if c == nil {
				return
			}
			go func() {
				msg := c()
				if b, ok := msg.(tea.BatchMsg); ok {
					for _, c := range b {
						run(c)
					}
					return
				}
				select {
				case msgs <- msg:
				default:
				}
			}()
		}
		run(m.Init())
		deadline := time.After(5 * time.Second)
		for !strings.Contains(m.Render(), "1 of 1 steps approved") {
			select {
			case msg := <-msgs:
				m.Update(msg)
			case <-deadline:
				t.Fatalf("%s:\n%s", name, m.Render())
			}
		}
	}
}
