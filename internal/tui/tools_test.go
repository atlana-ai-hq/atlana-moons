package tui

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/golden"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// answers records what the user replied to permission requests.
type answers struct {
	mu  sync.Mutex
	got []bool
}

func (a *answers) perm(tool, summary string) *provider.Permission {
	return &provider.Permission{Tool: tool, Summary: summary, Reply: func(allow bool) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.got = append(a.got, allow)
	}}
}

func (a *answers) list() []bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]bool(nil), a.got...)
}

func toolEv(name string, k moon.EventKind, t provider.ToolInfo) MoonEventMsg {
	return MoonEventMsg{Event: moon.Event{Moon: name, Kind: k, Tool: &t}}
}

func permEv(name string, p *provider.Permission) MoonEventMsg {
	return MoonEventMsg{Event: moon.Event{Moon: name, Kind: moon.EventPermission, Perm: p}}
}

func TestToolBlocksFrame(t *testing.T) {
	a := newFake("moon-a-ui")
	m := model(a)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24}) // tall enough for every block, the wrapped warning too
	a.setState(moon.Running)
	m.Update(ev("moon-a-ui", moon.EventTurnStart, "which agents?"))
	m.Update(ev("moon-a-ui", moon.EventDelta, "Checking. "))
	m.Update(toolEv("moon-a-ui", moon.EventToolCall, provider.ToolInfo{ID: "t1", Name: "mcp__atlana__validate", Input: `{"path": "packs"}`}))
	m.Update(toolEv("moon-a-ui", moon.EventToolResult, provider.ToolInfo{ID: "t1", Name: "mcp__atlana__validate", Output: "packs/a: ok\npacks/b: ok"}))
	m.Update(ev("moon-a-ui", moon.EventWarning, `MCP server "broken" is not available (failed); the moon goes on without it`))
	m.Update(ev("moon-a-ui", moon.EventDelta, "All packs are valid."))
	a.setState(moon.Idle)
	m.Update(ev("moon-a-ui", moon.EventTurnDone, "Checking. All packs are valid."))
	out := frame(m)
	if strings.Count(out, "Checking.") != 1 {
		t.Errorf("text before a tool call must show once:\n%s", out)
	}
	golden.RequireEqual(t, out)
}

func TestToolErrorAndLongResult(t *testing.T) {
	long := strings.Repeat("line\n", 20)
	e := renderTool(entry{role: roleToolResult, tool: &provider.ToolInfo{Name: "mcp__s__t", Output: long}}, 60)
	if !strings.Contains(e, "12 more lines") || !strings.Contains(e, "s/t result") {
		t.Errorf("long result: %q", e)
	}
	e = renderTool(entry{role: roleToolResult, tool: &provider.ToolInfo{Name: "mcp__s__t", Output: "boom", IsError: true}}, 60)
	if !strings.Contains(e, "(error)") {
		t.Errorf("error result: %q", e)
	}
}

func TestApprovalModalFrame(t *testing.T) {
	a, b := newFake("moon-a-ui"), newFake("moon-b-api")
	ans := &answers{}
	m := model(a, b)
	b.setState(moon.WaitingApproval)
	m.Update(permEv("moon-b-api", ans.perm("mcp__atlana__plan_install", `{"pack": "packs/ui"}`)))
	t.Run("badge", func(t *testing.T) { golden.RequireEqual(t, frame(m)) })
	m.SelectMoon("moon-b-api")
	t.Run("waiting", func(t *testing.T) { golden.RequireEqual(t, frame(m)) })
	m.Update(press("tab"))
	t.Run("modal", func(t *testing.T) { golden.RequireEqual(t, frame(m)) })
}

func TestApprovalKeys(t *testing.T) {
	a := newFake("moon-a-ui")
	ans := &answers{}
	m := model(a)
	m.Update(permEv("moon-a-ui", ans.perm("mcp__atlana__plan_install", "{}")))
	m.Update(permEv("moon-a-ui", ans.perm("mcp__atlana__scan", "{}")))
	m.Update(press("tab"))
	m.Update(press("x")) // ignored while the modal is open
	if m.ta.Value() != "" || len(ans.list()) != 0 {
		t.Fatalf("typing must not reach the prompt: %q %v", m.ta.Value(), ans.list())
	}
	if !strings.Contains(frame(m), "Allow atlana/plan_install?") || !strings.Contains(frame(m), "2 waiting") {
		t.Fatalf("modal:\n%s", frame(m))
	}
	m.Update(press("y"))
	if !strings.Contains(frame(m), "Allow atlana/scan?") {
		t.Fatalf("next request:\n%s", frame(m))
	}
	m.Update(press("tab"))
	m.Update(press("n"))
	if got := ans.list(); len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("answers %v", got)
	}
	out := frame(m)
	if strings.Contains(out, "Allow ") || !strings.Contains(out, "allowed atlana/plan_install") || !strings.Contains(out, "denied atlana/scan") {
		t.Fatalf("after answers:\n%s", out)
	}
}

func TestApprovalsDroppedWhenTurnEnds(t *testing.T) {
	a := newFake("moon-a-ui")
	ans := &answers{}
	m := model(a)
	m.Update(permEv("moon-a-ui", ans.perm("mcp__x__y", "{}")))
	m.Update(ev("moon-a-ui", moon.EventCancelled, ""))
	if len(m.queue) != 0 || strings.Contains(frame(m), "Allow ") {
		t.Fatal("a finished turn's requests must go away")
	}
}

func waitAnswers(t *testing.T, a *answers, n int) []bool {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for len(a.list()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("want %d answers, got %v", n, a.list())
		}
		time.Sleep(20 * time.Millisecond)
	}
	return a.list()
}

func contains(s string) func([]byte) bool {
	return func(b []byte) bool { return bytes.Contains(b, []byte(s)) }
}

// TestApprovalEndToEnd drives the real program: approve, deny, and a request
// that arrives while another moon is selected (badge, then the modal once
// that moon is selected). Nothing times out on its own.
func TestApprovalEndToEnd(t *testing.T) {
	a, b := newFake("moon-a-ui"), newFake("moon-b-api")
	ans := &answers{}
	tm := teatest.NewTestModel(t, New([]Moon{a, b}, PlainText()), teatest.WithInitialTermSize(80, 20))
	teatest.WaitFor(t, tm.Output(), contains("moon-b-api"), teatest.WithDuration(3*time.Second))

	// Approve on the selected moon.
	a.setState(moon.WaitingApproval)
	a.ch <- moon.Event{Moon: "moon-a-ui", Kind: moon.EventPermission, Perm: ans.perm("mcp__atlana__validate", `{"path":"packs"}`)}
	teatest.WaitFor(t, tm.Output(), contains("Allow atlana/validate?"), teatest.WithDuration(3*time.Second))
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	tm.Send(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if got := waitAnswers(t, ans, 1); !got[0] {
		t.Fatalf("want allow, got %v", got)
	}

	// Deny on the selected moon.
	a.ch <- moon.Event{Moon: "moon-a-ui", Kind: moon.EventPermission, Perm: ans.perm("mcp__atlana__plan_install", "{}")}
	teatest.WaitFor(t, tm.Output(), contains("plan_install?") /* the renderer may redraw only what changed */, teatest.WithDuration(3*time.Second))
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	tm.Send(tea.KeyPressMsg{Code: 'n', Text: "n"})
	if got := waitAnswers(t, ans, 2); got[1] {
		t.Fatalf("want deny, got %v", got)
	}
	a.setState(moon.Running)

	// A request for moon-b while moon-a is selected: a badge, no modal.
	b.setState(moon.WaitingApproval)
	b.ch <- moon.Event{Moon: "moon-b-api", Kind: moon.EventPermission, Perm: ans.perm("mcp__deploy__run", "{}")}
	teatest.WaitFor(t, tm.Output(), contains("!1"), teatest.WithDuration(3*time.Second))
	time.Sleep(200 * time.Millisecond) // well past any frame: it must still wait
	if n := len(ans.list()); n != 2 {
		t.Fatalf("a request on another moon must wait for the user, answers %v", ans.list())
	}
	tm.Send(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	teatest.WaitFor(t, tm.Output(), contains("Allow deploy/run?"), teatest.WithDuration(3*time.Second))
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	tm.Send(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if got := waitAnswers(t, ans, 3); !got[2] {
		t.Fatalf("want allow, got %v", got)
	}

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}
