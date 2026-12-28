package tui

import (
	"context"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// fakeMoon records calls; tests push events into its channel.
type fakeMoon struct {
	name, provider string
	mu             sync.Mutex
	state          moon.State
	sent           []string
	cancels        int
	ch             chan moon.Event
}

func newFake(name string) *fakeMoon {
	return &fakeMoon{name: name, provider: "claude", state: moon.Idle, ch: make(chan moon.Event, 64)}
}

func (f *fakeMoon) Name() string { return f.name }
func (f *fakeMoon) Spec() moonspec.Moon {
	return moonspec.Moon{Name: f.name, Provider: f.provider}
}
func (f *fakeMoon) State() moon.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}
func (f *fakeMoon) Usage() provider.Usage { return provider.Usage{In: 120, Out: 34} }
func (f *fakeMoon) Send(_ context.Context, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, text)
	return nil
}
func (f *fakeMoon) Cancel() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancels++
}
func (f *fakeMoon) Events() <-chan moon.Event { return f.ch }
func (f *fakeMoon) setState(s moon.State) {
	f.mu.Lock()
	f.state = s
	f.mu.Unlock()
}

func ev(name string, k moon.EventKind, text string) MoonEventMsg {
	return MoonEventMsg{Event: moon.Event{Moon: name, Kind: k, Text: text}}
}

func model(moons ...Moon) *Model {
	m := New(moons, PlainText())
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	return m
}

// frame is the screen without colors, for golden files.
// frame is the screen once a toast is over; attention_test.go looks at those.
func frame(m *Model) string {
	m.toast = toast{}
	return ansi.Strip(m.Render()) + "\n"
}

func press(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "alt+enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt}
	case "ctrl+n":
		return tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl}
	}
	return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
}

func typeText(m *Model, s string) {
	for _, r := range s {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func TestEmptyFrame(t *testing.T) {
	m := model(newFake("moon-a-ui"), newFake("moon-b-dev"))
	golden.RequireEqual(t, frame(m))
}

func TestNoMoonsFrame(t *testing.T) {
	golden.RequireEqual(t, frame(model()))
}

func TestStreamingFrame(t *testing.T) {
	a := newFake("moon-a-ui")
	m := model(a, newFake("moon-b-dev"))
	typeText(m, "review the header")
	m.Update(press("enter"))
	if len(a.sent) != 1 || a.sent[0] != "review the header" {
		t.Fatalf("sent %v", a.sent)
	}
	if m.ta.Value() != "" {
		t.Error("the prompt must clear after sending")
	}
	a.setState(moon.Running)
	m.Update(ev("moon-a-ui", moon.EventTurnStart, "review the header"))
	m.Update(ev("moon-a-ui", moon.EventDelta, "The header "))
	m.Update(ev("moon-a-ui", moon.EventDelta, "overlaps the logo"))
	// Deltas are coalesced: nothing new is drawn before the frame tick.
	if strings.Contains(frame(m), "overlaps") {
		t.Error("deltas must wait for the next frame")
	}
	m.Update(frameMsg{})
	golden.RequireEqual(t, frame(m))
}

func TestCancelledFrame(t *testing.T) {
	a := newFake("moon-a-ui")
	m := model(a)
	a.setState(moon.Running)
	m.Update(ev("moon-a-ui", moon.EventTurnStart, "hi"))
	m.Update(ev("moon-a-ui", moon.EventDelta, "partial answer"))
	m.Update(press("esc"))
	if a.cancels != 1 {
		t.Fatalf("Esc must cancel the running moon, cancels=%d", a.cancels)
	}
	a.setState(moon.Idle)
	m.Update(ev("moon-a-ui", moon.EventCancelled, "partial answer"))
	golden.RequireEqual(t, frame(m))
	// Esc on an idle moon does nothing.
	m.Update(press("esc"))
	if a.cancels != 1 {
		t.Error("Esc on an idle moon must not cancel")
	}
}

func TestCompactionAndErrorNotes(t *testing.T) {
	a := newFake("moon-a-ui")
	m := model(a)
	m.Update(MoonEventMsg{Event: moon.Event{Moon: "moon-a-ui", Kind: moon.EventCompacted, Turns: 4}})
	m.Update(MoonEventMsg{Event: moon.Event{Moon: "moon-a-ui", Kind: moon.EventError, Err: &provider.Error{Code: provider.CodeRateLimited, Message: "limit"}}})
	out := frame(m)
	if !strings.Contains(out, "context compacted: 4 older turns summarized") || !strings.Contains(out, "rate_limited: limit") {
		t.Errorf("notes missing:\n%s", out)
	}
}

func TestAltEnterAddsALine(t *testing.T) {
	a := newFake("moon-a-ui")
	m := model(a)
	typeText(m, "one")
	m.Update(press("alt+enter"))
	typeText(m, "two")
	if m.ta.Value() != "one\ntwo" {
		t.Errorf("value %q", m.ta.Value())
	}
	m.Update(press("enter"))
	if len(a.sent) != 1 || a.sent[0] != "one\ntwo" {
		t.Errorf("sent %v", a.sent)
	}
}

func TestStickToBottomUnlessScrolledUp(t *testing.T) {
	a := newFake("moon-a-ui")
	m := model(a)
	for i := 0; i < 30; i++ {
		m.Update(ev("moon-a-ui", moon.EventTurnDone, "line"))
	}
	if !m.vp.AtBottom() {
		t.Fatal("new content must stick to the bottom")
	}
	m.vp.ScrollUp(5)
	m.Update(ev("moon-a-ui", moon.EventTurnStart, "more"))
	m.Update(ev("moon-a-ui", moon.EventDelta, "text"))
	m.Update(frameMsg{})
	if m.vp.AtBottom() {
		t.Error("a user who scrolled up must stay where they are")
	}
}

func TestResizeWhileStreaming(t *testing.T) {
	a := newFake("moon-a-ui")
	m := model(a)
	m.Update(ev("moon-a-ui", moon.EventTurnStart, "hi"))
	m.Update(ev("moon-a-ui", moon.EventDelta, strings.Repeat("streaming words ", 20)))
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 16})
	m.Update(frameMsg{})
	for i, l := range strings.Split(strings.TrimRight(frame(m), "\n"), "\n") {
		if w := ansi.StringWidth(l); w > 60 {
			t.Errorf("line %d is %d wide after resize", i, w)
		}
	}
	if got := len(strings.Split(strings.TrimRight(frame(m), "\n"), "\n")); got != 16 {
		t.Errorf("frame has %d lines, want 16", got)
	}
	golden.RequireEqual(t, frame(m))
}

func TestSwitchMoons(t *testing.T) {
	a, b := newFake("moon-a-ui"), newFake("moon-b-dev")
	m := model(a, b)
	m.Update(ev("moon-b-dev", moon.EventTurnDone, "only b says this"))
	if strings.Contains(frame(m), "only b says this") {
		t.Error("another moon's chat must not show")
	}
	m.Update(press("ctrl+n"))
	if !strings.Contains(frame(m), "only b says this") {
		t.Error("ctrl+n must open the next moon's chat")
	}
}

// A long note (an MCP approval question) and a long error wrap, so their end
// ("y = yes, n = no", the hint) is never cut off at the panel's edge.
func TestLongNotesAndErrorsWrap(t *testing.T) {
	a := newFake("moon-a-ui")
	m := model(a)
	m.Update(ev("moon-a-ui", moon.EventWarning, `Start MCP server probe ("touch" "/tmp/moons-mcp-probe")? y = yes, n = no`))
	m.Update(MoonEventMsg{Event: moon.Event{Moon: "moon-a-ui", Kind: moon.EventError, Err: &provider.Error{Code: provider.CodeUnavailable,
		Message: "opencode gave no answer in 2m0s and was stopped. Its model may be out of credit or rate-limited: run `opencode models`."}}})
	out := strings.Join(strings.Fields(frame(m)), " ")
	for _, want := range []string{"n = no", "run `opencode models`."} {
		if !strings.Contains(out, want) {
			t.Errorf("%q was cut off:\n%s", want, frame(m))
		}
	}
}

// After a turn answered by a backup model, the status bar names it.
func TestStatusBarShowsTheBackupModel(t *testing.T) {
	a := newFake("moon-a-ui")
	m := model(a)
	m.Update(MoonEventMsg{Event: moon.Event{Moon: "moon-a-ui", Kind: moon.EventTurnDone, Text: "hi",
		Usage: &provider.Usage{Model: "opencode ollama/qwen3:8b", Backup: true}}}) // the failed model reported no usage
	if out := frame(m); !strings.Contains(out, "claude · opencode ollama/qwen3:8b (fallback)") {
		t.Fatalf("status bar:\n%s", out)
	}
	m.Update(MoonEventMsg{Event: moon.Event{Moon: "moon-a-ui", Kind: moon.EventTurnDone, Text: "again", Usage: &provider.Usage{}}})
	if out := frame(m); strings.Contains(out, "(fallback)") {
		t.Fatalf("still shown after the own model answered:\n%s", out)
	}
}
