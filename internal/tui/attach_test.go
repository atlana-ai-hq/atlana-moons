package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/golden"
)

func TestAttachedStatusFrame(t *testing.T) {
	f := newFake("moon-a")
	m := New([]Moon{f}, PlainText(), WithAttached("vps"))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	golden.RequireEqual(t, frame(m))

	// ctrl+c detaches: the server's turns are left alone.
	if _, cmd := m.Update(press("ctrl+c")); cmd == nil || f.cancels != 0 {
		t.Errorf("ctrl+c while attached: cmd %v, cancels %d", cmd, f.cancels)
	}
}

func TestDetachCommand(t *testing.T) {
	m := New([]Moon{newFake("moon-a")}, PlainText(), WithAttached("vps"))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	typeText(m, "/detach")
	if _, cmd := m.Update(press("enter")); cmd == nil {
		t.Fatal("/detach didn't quit")
	}

	local := model(newFake("moon-a"))
	typeText(local, "/detach")
	local.Update(press("enter"))
	if !strings.Contains(frame(local), "isn't attached") {
		t.Errorf("local /detach:\n%s", frame(local))
	}
}
