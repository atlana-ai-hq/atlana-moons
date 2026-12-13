package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
)

// fakeTask is a running task: a moon that names its template.
type fakeTask struct {
	*fakeMoon
	of string
}

func (f fakeTask) TaskOf() string { return f.of }

type fakeDelegator struct {
	calls [][2]string
	note  string
	err   error
}

func (d *fakeDelegator) Delegate(_ context.Context, name, prompt string) (Moon, string, error) {
	d.calls = append(d.calls, [2]string{name, prompt})
	if d.err != nil {
		return nil, "", d.err
	}
	return fakeTask{newFake("t_3f2a9c01ab2c"), name}, d.note, nil
}

// delegated runs what /delegate started and feeds the result back.
func delegated(t *testing.T, m *Model, cmd tea.Cmd) tea.Cmd {
	t.Helper()
	if cmd == nil {
		t.Fatal("/delegate started nothing")
	}
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		for _, c := range b {
			if c == nil {
				continue
			}
			if d, ok := c().(delegatedMsg); ok {
				msg = d
			}
		}
	}
	d, ok := msg.(delegatedMsg)
	if !ok {
		t.Fatalf("got %T", msg)
	}
	_, next := m.Update(d)
	return next
}

func delegateModel(d Delegator) (*Model, *fakeMoon) {
	a, b := newFake("moon-a-ui"), newFake("moon-b-dev")
	m := New([]Moon{a, b}, PlainText(), WithDelegate(d))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	return m, b
}

func TestDelegateOpensTaskChat(t *testing.T) {
	d := &fakeDelegator{}
	m, _ := delegateModel(d)
	typeText(m, `/delegate @moon-b-dev --prompt "add a settings page"`)
	_, cmd := m.Update(press("enter"))
	if strings.Contains(m.ta.Value(), "delegate") {
		t.Errorf("prompt not cleared: %q", m.ta.Value())
	}
	if next := delegated(t, m, cmd); next == nil {
		t.Error("the task's events aren't listened to")
	}
	if len(d.calls) != 1 || d.calls[0] != [2]string{"moon-b-dev", "add a settings page"} {
		t.Fatalf("calls %v", d.calls)
	}
	if cur := m.current(); cur == nil || cur.Name() != "t_3f2a9c01ab2c" {
		t.Fatalf("the task's chat isn't open: %v", cur)
	}
	// The task runs the prompt as its first turn.
	m.Update(ev("t_3f2a9c01ab2c", moon.EventTurnStart, "add a settings page"))
	m.Update(ev("t_3f2a9c01ab2c", moon.EventDelta, "Reading the settings code…"))
	golden.RequireEqual(t, frame(m))
	// The chat it was typed in says the task started.
	if c := m.chats["moon-a-ui"]; !strings.Contains(entriesText(c), "task t_3f2a9c01ab2c started") {
		t.Errorf("no note in the first chat: %q", entriesText(c))
	}
}

func entriesText(c *chat) string {
	var b strings.Builder
	for _, e := range c.entries {
		b.WriteString(e.text + "\n")
	}
	return b.String()
}

func TestDelegateUnknownMoon(t *testing.T) {
	d := &fakeDelegator{}
	m, _ := delegateModel(d)
	typeText(m, `/delegate @nope --prompt "do it"`)
	_, cmd := m.Update(press("enter"))
	if cmd != nil || len(d.calls) != 0 {
		t.Fatal("an unknown moon was delegated to")
	}
	if got := entriesText(m.chats["moon-a-ui"]); !strings.Contains(got, "unknown_moon: there is no moon named nope") {
		t.Errorf("chat %q", got)
	}
}

func TestDelegateAsksForThePrompt(t *testing.T) {
	d := &fakeDelegator{}
	m, _ := delegateModel(d)
	typeText(m, "/delegate @moon-b-dev")
	m.Update(press("enter"))
	if m.pal.asking == nil || m.pal.asking.specs[m.pal.asking.at].Name != "prompt" {
		t.Fatal("not asking for the prompt")
	}
	typeText(m, "fix the login bug")
	_, cmd := m.Update(press("enter"))
	delegated(t, m, cmd)
	if len(d.calls) != 1 || d.calls[0] != [2]string{"moon-b-dev", "fix the login bug"} {
		t.Fatalf("calls %v", d.calls)
	}
	// Tasks aren't offered where a command asks for a moon.
	typeText(m, "/delegate")
	m.Update(press("enter"))
	if p := m.pal.asking; p == nil || strings.Join(p.options, " ") != "@moon-a-ui @moon-b-dev" {
		t.Errorf("options %v", p)
	}
}

func TestDelegateNoteAndError(t *testing.T) {
	d := &fakeDelegator{note: "moon-b-dev has `access: read`, so this task only reads files and reports what it found"}
	m, _ := delegateModel(d)
	typeText(m, `/delegate @moon-b-dev --prompt "review it"`)
	_, cmd := m.Update(press("enter"))
	delegated(t, m, cmd)
	if got := entriesText(m.chats["t_3f2a9c01ab2c"]); !strings.Contains(got, "only reads files") {
		t.Errorf("task chat %q", got)
	}
	if !strings.Contains(m.sidebar(20), "task · moon-b-dev") {
		t.Error("the sidebar doesn't name the template")
	}

	d2 := &fakeDelegator{err: errors.New("not_a_git_repo: tasks need a git repository")}
	m2, _ := delegateModel(d2)
	typeText(m2, `/delegate @moon-b-dev --prompt "x"`)
	_, cmd = m2.Update(press("enter"))
	delegated(t, m2, cmd)
	if len(m2.moons) != 2 || !strings.Contains(entriesText(m2.chats["moon-a-ui"]), "not_a_git_repo") {
		t.Errorf("moons %d, chat %q", len(m2.moons), entriesText(m2.chats["moon-a-ui"]))
	}
}

func TestDelegateOffWhenAttached(t *testing.T) {
	m := model(newFake("moon-a-ui"))
	typeText(m, `/delegate @moon-a-ui --prompt "x"`)
	m.Update(press("enter"))
	if got := entriesText(m.chats["moon-a-ui"]); !strings.Contains(got, "only in the app on this machine") {
		t.Errorf("chat %q", got)
	}
}

func TestDelegateArgs(t *testing.T) {
	for _, c := range []struct {
		args         []string
		name, prompt string
		ok           bool
	}{
		{[]string{"@a", "--prompt", "do it"}, "a", "do it", true},
		{[]string{"a", "--prompt", "do it"}, "a", "do it", true},
		{[]string{"@a", "do", "it"}, "a", "do it", true},
		{[]string{"@a"}, "a", "", false},
		{[]string{"@a", "--prompt", "x", "extra"}, "", "", false},
		{nil, "", "", false},
	} {
		n, p, ok := delegateArgs(c.args)
		if n != c.name || p != c.prompt || ok != c.ok {
			t.Errorf("%v: %q %q %v", c.args, n, p, ok)
		}
	}
}
