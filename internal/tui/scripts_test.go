package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

func TestScriptApproval(t *testing.T) {
	a := NewScriptApprovals()
	f := newFake("moon-a")
	m := New([]Moon{f}, PlainText(), WithScriptApprovals(a))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})

	for _, tc := range []struct {
		key  string
		want bool
	}{{"y", true}, {"n", false}} {
		got := make(chan bool, 1)
		go func() {
			ok, _ := a.Approve(context.Background(), scripts.Request{Moon: "moon-a", Script: scripts.Script{Name: "lint-ui", Run: "scripts/lint-ui.sh"}})
			got <- ok
		}()
		msg := m.listenApprovals()()
		m.Update(msg)
		if !strings.Contains(frame(m), "Run script lint-ui") {
			t.Fatalf("no question:\n%s", frame(m))
		}
		m.Update(press("tab"))
		m.Update(tea.KeyPressMsg{Code: rune(tc.key[0]), Text: tc.key})
		select {
		case ok := <-got:
			if ok != tc.want {
				t.Errorf("%s: got %v", tc.key, ok)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no answer")
		}
		if m.ta.Value() != "" {
			t.Errorf("the answer key reached the prompt: %q", m.ta.Value())
		}
	}
}
