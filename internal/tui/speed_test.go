package tui

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/activity"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Mission-control US-5: how fast the app draws and answers keys with a large
// team. Run it with
//
//	go test ./internal/tui -run '^$' -bench Speed -benchtime 10x

const speedTasks = 120

// largeTeam is 3 orchestrators, 10 moons and speedTasks tasks, 40 of them
// working, with turns of a prompt, tool calls and a reply in one task's chat.
func largeTeam(w, h, turns int, opts ...Option) *Model {
	d := &fakeDelegator{}
	for i := range speedTasks {
		status := []string{"working", "reported", "approved"}[i%3]
		k := newTask(fmt.Sprintf("t_%012d", i), fmt.Sprintf("worker-%d", i%10), status)
		k.pending = i%30 == 1
		if status == "working" {
			k.setState(moon.Running)
		}
		d.tasks = append(d.tasks, k)
	}
	var moons []Moon
	for i := range 3 {
		moons = append(moons, roledMoon{newFake(fmt.Sprintf("lead-%d", i)), moonspec.RoleOrchestrator})
	}
	for i := range 10 {
		moons = append(moons, newFake(fmt.Sprintf("worker-%d", i)))
	}
	m := New(moons, append([]Option{WithDelegate(d)}, opts...)...)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m.SelectMoon("lead-1") // so the turns aren't drawn one by one
	for i := range turns {
		speedTurn(m, "lead-0", i)
	}
	m.SelectMoon("lead-0")
	return m
}

const speedReply = "I changed **two** files:\n\n- `web/login.go`\n- `web/routes.go`\n\n```go\nfunc login() error { return nil }\n```\n\nThe tests pass, and nothing else needed a change."

func speedTurn(m *Model, name string, i int) {
	send := func(e moon.Event) { e.Moon = name; m.Update(MoonEventMsg{Event: e}) }
	send(moon.Event{Kind: moon.EventTurnStart, Text: "Go on with the next step, please."})
	for j := range 3 {
		t := provider.ToolInfo{ID: fmt.Sprint(i, "-", j), Name: "Bash", Input: `{"command":"go test ./internal/... && make lint"}`}
		send(moon.Event{Kind: moon.EventToolCall, Tool: &t})
		r := t
		r.Output = strings.Repeat("ok  	example.com/pkg	0.412s\n", 10)
		send(moon.Event{Kind: moon.EventToolResult, Tool: &r})
	}
	send(moon.Event{Kind: moon.EventTurnDone, Text: speedReply})
}

// timed runs step for the benchmark and reports the 95th percentile too: one
// slow frame in ten is what a person notices.
func timed(b *testing.B, step func(i int)) {
	var took []time.Duration
	i := 0
	b.ReportAllocs()
	for b.Loop() {
		at := time.Now()
		step(i)
		took = append(took, time.Since(at))
		i++
	}
	slices.Sort(took)
	b.ReportMetric(float64(took[len(took)*95/100].Microseconds())/1000, "p95-ms")
}

// speedViews opens each view on m; keys move something in it, there and back.
var speedViews = []struct {
	name string
	open func(m *Model)
	keys [2]tea.KeyPressMsg
}{
	{"classic", func(m *Model) { m.shell.on = false }, [2]tea.KeyPressMsg{{Code: 'a', Text: "a"}, {Code: tea.KeyBackspace}}},
	{"chat", func(m *Model) { keys(m, "c") }, [2]tea.KeyPressMsg{{Code: 'a', Text: "a"}, {Code: tea.KeyBackspace}}},
	{"mission", func(m *Model) { keys(m, "tab") }, [2]tea.KeyPressMsg{{Code: tea.KeyDown}, {Code: tea.KeyUp}}},
	{"fleet", func(m *Model) { keys(m, "f", "tab") }, [2]tea.KeyPressMsg{{Code: tea.KeyDown}, {Code: tea.KeyUp}}},
	{"activity", func(m *Model) { keys(m, "l"); poll(m) }, [2]tea.KeyPressMsg{{Code: tea.KeyUp}, {Code: tea.KeyDown}}},
	{"decision", func(m *Model) { keys(m, "tab", "enter") }, [2]tea.KeyPressMsg{{Code: tea.KeyTab}, {Code: tea.KeyTab, Mod: tea.ModShift}}},
}

func speedModel(turns int) *Model {
	m := largeTeam(160, 48, turns, WithUI(UIMission, false), WithActivity(activity.New(time.Now)))
	for i := range speedTasks {
		m.Update(MoonEventMsg{Event: moon.Event{Moon: fmt.Sprintf("t_%012d", i), Kind: moon.EventToolCall, At: time.Now(), Tool: &provider.ToolInfo{ID: "x", Name: "Bash", Input: `{"command":"make"}`}}})
		if i%30 == 1 {
			m.waitMerge(fmt.Sprintf("t_%012d", i), headA)
		}
	}
	o := records(time.Now())
	for i := range 30 {
		g := o.Goals.Items[1]
		g.ID = fmt.Sprintf("g_%d", i+10)
		o.Goals.Items = append(o.Goals.Items, g)
	}
	m.Update(overviewMsg(o))
	return m
}

func BenchmarkSpeed(b *testing.B) {
	for _, turns := range []int{0, 50, 250} { // 0, 400 and 2,000 events in the open chat
		for _, v := range speedViews {
			m := speedModel(turns)
			v.open(m)
			name := fmt.Sprintf("%s/events=%d", v.name, turns*8)
			b.Run("draw/"+name, func(b *testing.B) { timed(b, func(int) { _ = m.Render() }) })
			b.Run("key/"+name, func(b *testing.B) {
				timed(b, func(i int) { m.Update(v.keys[i%2]); _ = m.Render() })
			})
			// A tool call of a task whose chat isn't open.
			b.Run("event/"+name, func(b *testing.B) {
				timed(b, func(i int) {
					m.Update(MoonEventMsg{Event: moon.Event{Moon: "t_000000000003", Kind: moon.EventToolCall, At: time.Now(), Tool: &provider.ToolInfo{ID: fmt.Sprint(i), Name: "Bash", Input: `{"command":"make"}`}}})
					_ = m.Render()
				})
			})
			// One frame of a reply streaming into the open chat, 30 a second.
			m.Update(MoonEventMsg{Event: moon.Event{Moon: "lead-0", Kind: moon.EventTurnStart, Text: "go"}})
			b.Run("stream/"+name, func(b *testing.B) {
				timed(b, func(int) {
					m.Update(MoonEventMsg{Event: moon.Event{Moon: "lead-0", Kind: moon.EventDelta, Text: "word "}})
					m.Update(frameMsg{})
					_ = m.Render()
				})
			})
		}
	}
}

// BenchmarkSpeedMemory is what the app keeps after 2,000 events.
func BenchmarkSpeedMemory(b *testing.B) {
	heap := func() uint64 {
		var s runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&s)
		return s.HeapAlloc
	}
	for b.Loop() {
		empty := heap()
		m := speedModel(0)
		start := heap()
		full := speedModel(250)
		end := heap()
		b.ReportMetric(float64(start-empty)/(1<<20), "start-MB")
		b.ReportMetric(float64(end-start)/(1<<20), "2000-events-MB")
		runtime.KeepAlive(m)
		runtime.KeepAlive(full)
	}
}
