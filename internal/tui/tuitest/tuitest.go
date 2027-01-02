// Package tuitest runs the terminal app in tests: a person's keys go in, and
// the screen is read as text. Only tests use it.
package tuitest

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// Wait is how long a screen may take to show something.
const Wait = 10 * time.Second

// Terminal is the app on a screen of 80x24.
type Terminal struct {
	*tui.Model     // nil for the workspace screen
	app        app // what runs
	t          testing.TB
	msgs       chan tea.Msg
}

type app interface {
	Init() tea.Cmd
	Update(tea.Msg) (tea.Model, tea.Cmd)
	Render() string
}

// NewWorkspace opens the workspace screen.
func NewWorkspace(t testing.TB, w *tui.Workspace) *Terminal { return start(t, nil, w) }

func start(t testing.TB, m *tui.Model, a app) *Terminal {
	x := &Terminal{t: t, msgs: make(chan tea.Msg, 1024), Model: m, app: a}
	x.Size(80, 24)
	x.run(a.Init())
	return x
}

// New opens the app; ui is tui.UIClassic or tui.UIMission.
func New(t testing.TB, moons []tui.Moon, ui string, opts ...tui.Option) *Terminal {
	m := tui.New(moons, append(opts, tui.PlainText(), tui.WithUI(ui, false))...)
	return start(t, m, m)
}

// Size resizes the screen.
func (x *Terminal) Size(w, h int) { x.send(tea.WindowSizeMsg{Width: w, Height: h}) }

func (x *Terminal) send(msg tea.Msg) {
	_, c := x.app.Update(msg)
	x.run(c)
}

// run starts what Update asked for; the listeners among it wait for ever.
func (x *Terminal) run(c tea.Cmd) {
	if c == nil {
		return
	}
	go func() {
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				x.run(c)
			}
		case nil:
		default:
			x.msgs <- msg
		}
	}()
}

// Screen is what the person sees.
func (x *Terminal) Screen() string { return ansi.Strip(x.app.Render()) }

// Until handles messages until done says the screen is right.
func (x *Terminal) Until(what string, done func(screen string) bool) {
	x.t.Helper()
	deadline := time.After(Wait)
	for !done(x.Screen()) {
		select {
		case msg := <-x.msgs:
			x.send(msg)
		case <-deadline:
			x.t.Fatalf("%s:\n%s", what, x.Screen())
		}
	}
}

// Shows waits for every text to be on the screen at once.
func (x *Terminal) Shows(texts ...string) {
	x.t.Helper()
	x.Until("not on the screen: "+strings.Join(texts, " | "), func(s string) bool {
		for _, text := range texts {
			if !strings.Contains(s, text) {
				return false
			}
		}
		return true
	})
}

// Hides waits for text to leave the screen.
func (x *Terminal) Hides(text string) {
	x.t.Helper()
	x.Until("still on the screen: "+text, func(s string) bool { return !strings.Contains(s, text) })
}

// Key presses keys, one after the other.
func (x *Terminal) Key(codes ...rune) {
	for _, r := range codes {
		k := tea.KeyPressMsg{Code: r}
		if r >= ' ' && r <= '~' {
			k.Text = string(r)
		}
		x.send(k)
	}
}

// Type writes a line and presses Enter.
func (x *Terminal) Type(line string) {
	x.Key([]rune(line)...)
	x.Key(tea.KeyEnter)
}

// Press moves the focus with Tab to the button with label, and presses it.
func (x *Terminal) Press(label string) {
	x.t.Helper()
	x.Focus(label)
	x.Key(tea.KeyEnter)
}

// Focus waits for the button with label and moves the focus to it with Tab.
func (x *Terminal) Focus(label string) {
	x.t.Helper()
	x.Until("no button "+label, func(s string) bool {
		return strings.Contains(s, "  "+label+"  ") || strings.Contains(s, "[ "+label+" ]")
	})
	for range 12 {
		if strings.Contains(x.Screen(), "[ "+label+" ]") {
			return
		}
		x.Key(tea.KeyTab)
	}
	x.t.Fatalf("Tab doesn't reach the button %q:\n%s", label, x.Screen())
}

// Open selects the row that contains text in the list with the focus, going
// down from the top, and presses Enter.
func (x *Terminal) Open(text string) {
	x.t.Helper()
	x.Key(tea.KeyPgUp, tea.KeyPgUp, tea.KeyPgUp, tea.KeyPgUp)
	for range 60 {
		for l := range strings.SplitSeq(x.Screen(), "\n") {
			for part := range strings.SplitSeq(l, "│") {
				if strings.HasPrefix(part, "› ") && strings.Contains(part, text) && !strings.HasPrefix(l, "│"+part+"││") {
					x.Key(tea.KeyEnter)
					return
				}
			}
		}
		x.Key(tea.KeyDown)
	}
	x.t.Fatalf("no row with %q:\n%s", text, x.Screen())
}
