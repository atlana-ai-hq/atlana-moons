package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/activity"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// asked counts the requests and can fail them.
type asked struct {
	*activity.Store
	reqs []mission.ActivityRequest
	err  error
}

func (a *asked) Activity(ctx context.Context, q mission.ActivityRequest) (mission.ActivityPage, error) {
	a.reqs = append(a.reqs, q)
	if a.err != nil {
		return mission.ActivityPage{}, a.err
	}
	return a.Store.Activity(ctx, q)
}

var clock10 = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

// busyTeam is team with some activity: one second between events.
func busyTeam(t *testing.T, w, h int) (*Model, *asked) {
	t.Helper()
	a := &asked{Store: activity.New(func() time.Time { return clock10.Add(-time.Minute) })}
	m, _, _ := team(t, w, h, WithActivity(a))
	a.reqs = nil
	at := clock10.Add(-30 * time.Second)
	add := func(name string, k moon.EventKind, tool *provider.ToolInfo) {
		at = at.Add(time.Second)
		m.Update(MoonEventMsg{Event: moon.Event{Moon: name, Kind: k, Tool: tool, At: at}})
	}
	bash := func(id, out string, failed bool) *provider.ToolInfo {
		return &provider.ToolInfo{ID: id, Name: "Bash", Input: `{"command":"go test ./` + id + ` && make lint"}`, Output: out, IsError: failed}
	}
	add("tech-lead", moon.EventTurnStart, nil)
	add("t_bbbbbbbbbbbb", moon.EventTurnStart, nil)
	add("t_bbbbbbbbbbbb", moon.EventToolCall, bash("one", "", false))
	add("t_bbbbbbbbbbbb", moon.EventToolResult, bash("one", "--- FAIL: TestOne\nFAIL\x1b[2J\n", true))
	add("tech-lead", moon.EventTurnDone, nil)
	add("t_bbbbbbbbbbbb", moon.EventToolCall, bash("two", "", false))
	return m, a
}

// TestMain sets what is the same for every test before any starts: some leave
// timers behind, so changing it later would be a race.
func TestMain(m *testing.M) {
	time.Local = time.UTC
	pollTick = func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { return nil }
	toastTick, pulseTick = pollTick, pollTick
	os.Exit(m.Run())
}

// runNow runs what Update asked for, but doesn't wait for what never answers.
func runNow(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		switch msg := msg.(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				runNow(m, c)
			}
		case activityMsg, reportMsg, gitMsg, evidenceMsg, reviewMsg, answeredMsg, taskDoneMsg:
			_, next := m.Update(msg)
			runNow(m, next)
		}
	case <-time.After(2 * time.Second):
	}
}

func hit(m *Model, ks ...string) {
	for _, k := range ks {
		_, cmd := m.Update(activityPress(k))
		runNow(m, cmd)
	}
}

func activityPress(k string) tea.KeyPressMsg {
	switch k {
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	}
	return pressKey(k)
}

// poll is one tick of the open view.
func poll(m *Model) {
	for _, l := range m.shell.layers {
		if l.kind == layerActivity {
			p, err := m.activity.Activity(context.Background(), mission.ActivityRequest{Agent: l.act.agent, Epoch: l.act.page.Epoch, After: l.act.page.Rev})
			m.Update(activityMsg{gen: l.act.gen, page: p, err: err})
		}
	}
}

func TestActivityFrames(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.English, i18n.Portuguese} {
		i18n.Set(lang)
		t.Cleanup(func() { i18n.Set(i18n.English) })
		for _, s := range shellSizes {
			m, _ := busyTeam(t, s[0], s[1])
			name := fmt.Sprintf("%s-%dx%d", lang, s[0], s[1])
			hit(m, "l")
			t.Run(name+"-list", func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
			hit(m, "up", "enter")
			t.Run(name+"-output", func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
		}
	}
}

func TestActivityOfOneMoon(t *testing.T) {
	m, a := busyTeam(t, 120, 40)
	m.shell.sideKey = keyAgent + "t_bbbbbbbbbbbb"
	hit(m, "enter")
	if out := frame(m); !strings.Contains(out, "[ Open the chat ]") || !strings.Contains(out, "Activity") {
		t.Fatalf("details:\n%s", out)
	}
	hit(m, "tab", "enter")
	out := frame(m)
	if !strings.Contains(out, "Activity · t_bbbbbbbbbbbb") || !strings.Contains(out, "✗ failed · Bash · 1 s · go test ./one") || strings.Contains(out, "tech-lead ") {
		t.Fatalf("activity:\n%s", out)
	}
	hit(m, "esc")
	if l := m.shell.top(); l == nil || l.kind != layerInspector || l.focus != buttonActivity {
		t.Fatalf("Esc goes back to the details: %+v", l)
	}
	hit(m, "shift+tab", "enter")
	if !m.shell.chat || m.currentName() != "t_bbbbbbbbbbbb" {
		t.Error("the first button opens the chat")
	}
	for _, q := range a.reqs {
		if q.Agent != "t_bbbbbbbbbbbb" {
			t.Errorf("asked for %+v", q)
		}
	}
}

// New rows are followed until the person moves away from the newest one.
func TestActivityFollowsTheNewest(t *testing.T) {
	m, _ := busyTeam(t, 80, 24)
	hit(m, "l")
	v := m.shell.top().act
	more := func(n int) {
		for range n {
			m.Update(MoonEventMsg{Event: moon.Event{Moon: "tech-lead", Kind: moon.EventWarning, Text: "w", At: clock10}})
		}
		poll(m)
	}
	more(30)
	if v.sel != v.rows[len(v.rows)-1].Seq || !strings.Contains(frame(m), "› 10:00:00 tech-lead") {
		t.Fatalf("selected %d of %d:\n%s", v.sel, len(v.rows), frame(m))
	}
	hit(m, "up", "up")
	sel, before := v.sel, frame(m)
	more(5)
	if v.sel != sel || frame(m) != before {
		t.Fatalf("new rows moved it from %d to %d", sel, v.sel)
	}
	hit(m, "end")
	more(1)
	if v.sel != v.rows[len(v.rows)-1].Seq {
		t.Error("End follows again")
	}
	hit(m, "home")
	first := v.sel
	more(mission.ActivityRows) // the selected row is no longer kept
	if v.sel <= first || v.sel != v.rows[0].Seq || len(v.rows) != mission.ActivityRows || !strings.Contains(frame(m), "Older rows not shown: ") {
		t.Errorf("selected %d, first %d, %d rows:\n%s", v.sel, v.rows[0].Seq, len(v.rows), frame(m))
	}
}

func TestActivityOutputStaysAndUpdates(t *testing.T) {
	m, _ := busyTeam(t, 80, 24)
	hit(m, "l", "enter")
	o := m.shell.top().out
	if out := frame(m); o == nil || !strings.Contains(out, "● running") || !strings.Contains(out, "go test ./two") {
		t.Fatalf("output:\n%s", out)
	}
	lines := strings.Repeat("a line\n", 100)
	m.Update(MoonEventMsg{Event: moon.Event{Moon: "t_bbbbbbbbbbbb", Kind: moon.EventToolResult, Tool: &provider.ToolInfo{ID: "two", Name: "Bash", Output: lines + "the end"}, At: clock10}})
	l := m.shell.layers[0].act
	p, _ := m.activity.Activity(t.Context(), mission.ActivityRequest{Epoch: l.page.Epoch, After: l.page.Rev})
	_, cmd := m.Update(activityMsg{gen: l.gen, page: p})
	runNow(m, cmd)
	hit(m, "end")
	if !strings.Contains(frame(m), "the end") {
		t.Errorf("after its result:\n%s", frame(m))
	}
	hit(m, "home", "pgup", "down")
	if o := m.shell.top().out; o.top != 1 {
		t.Errorf("scrolled to %d", o.top)
	}
	hit(m, "esc", "esc")
	if m.shell.top() != nil {
		t.Error("Esc closes one at a time")
	}
}

// Only a view that shows asks for anything, and asks only for what changed.
func TestActivityAsksOnlyWhileOpen(t *testing.T) {
	m, a := busyTeam(t, 80, 24)
	poll(m)
	if len(a.reqs) != 0 {
		t.Fatalf("closed, and asked %v", a.reqs)
	}
	hit(m, "l")
	v := m.shell.top().act
	if len(a.reqs) != 1 || v.gen == 0 {
		t.Fatalf("asked %v", a.reqs)
	}
	poll(m)
	if q := a.reqs[1]; q.After == 0 || q.Epoch == 0 {
		t.Errorf("asked for everything again: %+v", q)
	}
	hit(m, "c")
	m.SelectMoon("sentry") // nothing waits there; else Mission opens on it
	poll(m)
	if v.gen != 0 {
		t.Error("asks from behind the chats")
	}
	n := len(a.reqs)
	hit(m, "shift+tab")
	if len(a.reqs) != n+1 || v.gen == 0 {
		t.Error("coming back must go on")
	}
	gen := v.gen
	hit(m, "l")
	m.Update(activityMsg{gen: gen, err: errors.New("late")})
	if m.shell.top() != nil || strings.Contains(frame(m), "late") {
		t.Error("an answer after closing does nothing")
	}
}

type apiMoon struct{ *fakeMoon }

func (apiMoon) Spec() moonspec.Moon { return moonspec.Moon{Provider: "claude", Auth: "api_key"} }

func TestActivitySaysWhatItCannotShow(t *testing.T) {
	m, a := busyTeam(t, 120, 40)
	hit(m, "l")
	a.err = errors.New("the server\x1b[2J went away")
	poll(m)
	if out := frame(m); !strings.Contains(out, "the server went away") || !strings.Contains(out, "go test ./one") {
		t.Errorf("a failed read keeps what was shown:\n%s", out)
	}
	a.err = nil
	poll(m)
	if strings.Contains(frame(m), "went away") {
		t.Error("the error must go away")
	}
	if !provider.ReportsTools("claude", provider.ModeSubscription) || provider.ReportsTools("claude", provider.ModeAPIKey) || provider.ReportsTools("grok", provider.ModeSubscription) {
		t.Error("only the Claude and OpenCode CLIs report tool calls")
	}
	m.moons = []Moon{apiMoon{newFake("tech-lead")}}
	if !strings.Contains(frame(m), "Tool calls aren't reported by: claude (api_key)") {
		t.Errorf("an API key:\n%s", frame(m))
	}
	m2, _, _ := team(t, 80, 24)
	keys(m2, "l")
	if !strings.Contains(frame(m2), "Activity isn't available in this session.") {
		t.Errorf("none:\n%s", frame(m2))
	}
}

func TestDiscardedTaskLeavesTheActivity(t *testing.T) {
	m, _ := busyTeam(t, 80, 24)
	hit(m, "l")
	m.onTaskUpdate(TaskUpdate{ID: "t_bbbbbbbbbbbb", Removed: true})
	poll(m)
	if v := m.shell.top().act; len(v.rows) == 0 || slices.ContainsFunc(v.rows, func(r mission.ActivityRow) bool { return r.Agent != "tech-lead" }) {
		t.Errorf("rows %v", v.rows)
	}
}

func BenchmarkActivityFrame(b *testing.B) {
	a := activity.New(time.Now)
	m := New([]Moon{newFake("moon-a-ui")}, PlainText(), WithUI(UIMission, false), WithActivity(a))
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 48})
	for i := range mission.ActivityRows {
		a.Follow(moon.Event{Moon: "moon-a-ui", Kind: moon.EventToolCall, Tool: &provider.ToolInfo{ID: fmt.Sprint(i), Name: "Bash", Input: `{"command":"make"}`}})
	}
	m.Update(pressKey("l"))
	poll(m)
	for b.Loop() {
		_ = m.Render()
	}
}
