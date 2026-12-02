package tui

import (
	"bytes"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
)

// TestEndToEnd drives the real Bubble Tea program with a fake moon: typing a
// prompt sends it, and the moon's streamed events show in the chat.
func TestEndToEnd(t *testing.T) {
	a := newFake("moon-a-ui")
	tm := teatest.NewTestModel(t, New([]Moon{a}, PlainText()), teatest.WithInitialTermSize(80, 20))
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool { return bytes.Contains(b, []byte("moon-a-ui")) },
		teatest.WithDuration(3*time.Second))

	tm.Type("hello moon")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.mu.Lock()
		n := len(a.sent)
		a.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the prompt was not sent to the moon")
		}
		time.Sleep(20 * time.Millisecond)
	}

	a.setState(moon.Running)
	a.ch <- moon.Event{Moon: "moon-a-ui", Kind: moon.EventTurnStart, Text: "hello moon"}
	a.ch <- moon.Event{Moon: "moon-a-ui", Kind: moon.EventDelta, Text: "Hi! I review UI."}
	a.setState(moon.Idle)
	a.ch <- moon.Event{Moon: "moon-a-ui", Kind: moon.EventTurnDone, Text: "Hi! I review UI."}
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool { return bytes.Contains(b, []byte("I review UI")) },
		teatest.WithDuration(3*time.Second))

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}
