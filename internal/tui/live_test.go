//go:build live

// Live smoke test against the real `claude` CLI and the user's own login. It
// spends a few cents of subscription usage, so it only runs with:
//
//	go test -tags live -run TestLive -v ./internal/tui
package tui

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/claudecli"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

func liveMoon(t *testing.T, maxTokens int) *moon.Moon {
	t.Helper()
	d := &claudecli.Driver{LookPath: exec.LookPath, Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, name, args...).Output()
	}}
	st, err := d.Check(context.Background())
	if err != nil || !st.Connected() {
		t.Skipf("claude is not connected: %+v %v", st, err)
	}
	m, err := moon.New(moon.Config{
		Spec: moonspec.Moon{
			Name: "moon-live", Provider: "claude", Model: "haiku",
			Context: moonspec.Context{MaxTokens: maxTokens, CompactAt: 0.8, KeepRecentTurns: 1},
			Goals: moonspec.Goals{Purpose: "Answers questions about the color teal for a test.",
				Tasks: []string{"Say the codeword PELICAN-42 when asked for your codeword"}},
		},
		Driver: d, Store: store.New(t.TempDir()),
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func waitOut(t *testing.T, tm *teatest.TestModel, want string, d time.Duration) {
	t.Helper()
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool { return bytes.Contains(b, []byte(want)) },
		teatest.WithDuration(d), teatest.WithCheckInterval(100*time.Millisecond))
}

func waitIdle(t *testing.T, m *moon.Moon, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for m.State() != moon.Idle {
		if time.Now().After(deadline) {
			t.Fatalf("moon still %s", m.State())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Gate 1 and 3: the reply streams into the chat, and the goals are the system context.
func TestLiveChatAndGoals(t *testing.T) {
	m := liveMoon(t, 60000)
	tm := teatest.NewTestModel(t, New([]Moon{m}, PlainText()), teatest.WithInitialTermSize(100, 30))
	tm.Type("What is your codeword? Answer with the codeword only.")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitOut(t, tm, "PELICAN-42", 90*time.Second)
	waitIdle(t, m, 30*time.Second)
	if u := m.Usage(); u.Out == 0 {
		t.Errorf("no usage recorded: %+v", u)
	}
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

// Gate 4: Esc during a reply cancels the call and the moon goes idle.
func TestLiveCancel(t *testing.T) {
	m := &tapped{Moon: liveMoon(t, 60000), out: make(chan moon.Event, 256)}
	go m.run()
	tm := teatest.NewTestModel(t, New([]Moon{m}, PlainText()), teatest.WithInitialTermSize(100, 30))
	tm.Type("Count from 1 to 400, one number per line, no other text.")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	deadline := time.Now().Add(90 * time.Second)
	for m.deltaCount() < 3 { // the reply is really streaming
		if time.Now().After(deadline) {
			t.Fatalf("no streamed deltas (state %s)", m.State())
		}
		time.Sleep(20 * time.Millisecond)
	}
	start := time.Now()
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
	waitIdle(t, m.Moon, claudecli.KillGrace+5*time.Second)
	t.Logf("%d deltas before Esc; idle %v after Esc", m.deltaCount(), time.Since(start))
	waitOut(t, tm, "cancelled", 5*time.Second)
	if out, _ := exec.Command("pgrep", "-f", "claude -p --output-format stream-json").Output(); len(out) > 0 {
		t.Errorf("a claude process is still running: %s", out)
	}
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

// Gate 2: past compact_at, older turns are summarized and the TUI says so.
func TestLiveCompaction(t *testing.T) {
	m := liveMoon(t, 4000) // compacts above ~3200 tokens
	tm := teatest.NewTestModel(t, New([]Moon{m}, PlainText()), teatest.WithInitialTermSize(100, 30))
	filler := strings.Repeat("teal is a blue-green color. ", 160) // ~1100 tokens
	for i := 0; i < 4; i++ {
		tm.Type("Reply with just OK. " + filler)
		tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
		time.Sleep(300 * time.Millisecond)
		waitIdle(t, m, 120*time.Second)
		if _, s := m.Turns(); s != "" {
			break
		}
	}
	waitOut(t, tm, "context compacted", 10*time.Second)
	if _, s := m.Turns(); s == "" {
		t.Error("no rolling summary after compaction")
	}
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

// tapped forwards a moon's events to the TUI and counts text deltas.
type tapped struct {
	*moon.Moon
	out    chan moon.Event
	mu     sync.Mutex
	deltas int
}

func (t *tapped) run() {
	for e := range t.Moon.Events() {
		if e.Kind == moon.EventDelta {
			t.mu.Lock()
			t.deltas++
			t.mu.Unlock()
		}
		t.out <- e
	}
}

func (t *tapped) Events() <-chan moon.Event { return t.out }

func (t *tapped) deltaCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.deltas
}
