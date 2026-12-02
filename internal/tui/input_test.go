package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
)

func keyMsg(code rune, mod tea.KeyMod) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code, Mod: mod} }

var (
	up    = keyMsg(tea.KeyUp, 0)
	down  = keyMsg(tea.KeyDown, 0)
	left  = keyMsg(tea.KeyLeft, 0)
	right = keyMsg(tea.KeyRight, 0)
)

func TestHistory(t *testing.T) {
	a := newFake("moon-a")
	m := model(a)
	for _, s := range []string{"first", "second", "second"} { // a repeat is kept once
		typeText(m, s)
		m.Update(press("enter"))
	}
	typeText(m, "draft")
	m.Update(up)
	if got := m.ta.Value(); got != "second" {
		t.Fatalf("↑ shows %q, want the last prompt", got)
	}
	m.Update(up)
	if got := m.ta.Value(); got != "first" {
		t.Fatalf("↑↑ shows %q", got)
	}
	m.Update(up) // the oldest: stays
	if got := m.ta.Value(); got != "first" {
		t.Fatalf("past the oldest: %q", got)
	}
	m.Update(down)
	m.Update(down)
	if got := m.ta.Value(); got != "draft" {
		t.Fatalf("↓ past the newest must bring the draft back, got %q", got)
	}
	// ↑ on a later line of a multi-line prompt moves the cursor instead.
	m.ta.SetValue("line one\nline two")
	m.Update(up)
	if got := m.ta.Value(); got != "line one\nline two" {
		t.Errorf("↑ inside a multi-line prompt replaced it: %q", got)
	}
	if strings.Join(a.sent, ",") != "first,second,second" {
		t.Errorf("sent %v", a.sent)
	}
}

func TestArrowsSwitch(t *testing.T) {
	m := model(newFake("moon-a"), newFake("moon-b"))
	m.Update(right)
	if m.currentName() != "moon-b" {
		t.Fatalf("→ on an empty prompt: %s", m.currentName())
	}
	m.Update(right) // wraps
	if m.currentName() != "moon-a" {
		t.Fatalf("→ wraps: %s", m.currentName())
	}
	m.Update(left)
	if m.currentName() != "moon-b" {
		t.Fatalf("←: %s", m.currentName())
	}
	typeText(m, "hi")
	m.Update(left) // moves the cursor in the prompt
	if m.currentName() != "moon-b" || m.ta.Value() != "hi" {
		t.Fatalf("← with text must not switch: %s %q", m.currentName(), m.ta.Value())
	}
	m.Update(keyMsg(tea.KeyLeft, tea.ModAlt))
	if m.currentName() != "moon-a" || m.ta.Value() != "hi" {
		t.Fatalf("alt+← always switches and keeps the prompt: %s %q", m.currentName(), m.ta.Value())
	}
}

func TestMouse(t *testing.T) {
	m, _ := groupModel(t, &member{name: "moon-a", replies: []string{"x"}}, &member{name: "moon-b", replies: []string{"x"}})
	m.addGroup("g1")
	m.layout()
	rows := strings.Split(ansi.Strip(m.Render()), "\n")
	find := func(s string) int {
		for y, r := range rows {
			if strings.Contains(r, s) {
				return y
			}
		}
		t.Fatalf("%q not on screen", s)
		return -1
	}
	click := func(y int) { m.Update(tea.MouseClickMsg{X: 3, Y: y, Button: tea.MouseLeft}) }

	click(find("moon-b"))
	if m.currentName() != "moon-b" {
		t.Errorf("click on moon-b selected %q", m.currentName())
	}
	click(find("moon-a") + 1) // the provider line under a moon
	if m.currentName() != "moon-a" {
		t.Errorf("click under moon-a selected %q", m.currentName())
	}
	click(find("Groups") + 1)
	if m.currentName() != "g1" {
		t.Errorf("click on the group selected %q", m.currentName())
	}
	before := m.currentName()
	click(find("Moons")) // a heading selects nothing
	m.Update(tea.MouseClickMsg{X: 60, Y: 3, Button: tea.MouseLeft})
	if m.currentName() != before {
		t.Errorf("heading or chat click changed the selection to %q", m.currentName())
	}

	// The wheel scrolls the chat.
	m.SelectMoon("moon-a")
	for i := 0; i < 40; i++ {
		m.Update(ev("moon-a", moon.EventTurnStart, "line"))
	}
	m.vp.GotoBottom()
	at := m.vp.YOffset()
	m.Update(tea.MouseWheelMsg{X: 60, Y: 5, Button: tea.MouseWheelUp})
	if m.vp.YOffset() >= at {
		t.Errorf("wheel up didn't scroll: %d → %d", at, m.vp.YOffset())
	}
}
