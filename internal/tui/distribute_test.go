package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// distributor is a fakeDelegator that distributes streams (US-47).
type distributor struct {
	*fakeDelegator
	dry  []bool
	text string
	err  error
}

func (d *distributor) Distribute(_ context.Context, dry bool) (string, error) {
	d.dry = append(d.dry, dry)
	return d.text, d.err
}

func TestDistributeCommand(t *testing.T) {
	run := func(m *Model, line string) {
		typeText(m, line)
		_, cmd := m.Update(press("enter"))
		runAfter(m, cmd)
	}
	d := &distributor{fakeDelegator: &fakeDelegator{}, text: "dev started on stream us-1-s1: First (task t_aaaaaaaaaaaa, branch moons/task-t_aaaaaaaaaaaa)\n"}
	m, _ := delegateModel(d)
	run(m, "/distribute")
	run(m, "/distribute --dry-run")
	if len(d.dry) != 2 || d.dry[0] || !d.dry[1] {
		t.Fatalf("calls %v", d.dry)
	}
	chat := entriesText(m.chats["moon-a-ui"])
	if !strings.Contains(chat, "starting the plan's ready streams") || !strings.Contains(chat, "dev started on stream us-1-s1") {
		t.Errorf("chat:\n%s", chat)
	}
	// What started before an error is shown with it.
	d.err = errors.New("boom")
	run(m, "/distribute")
	if chat := entriesText(m.chats["moon-a-ui"]); !strings.Contains(chat, "boom") {
		t.Errorf("error not shown:\n%s", chat)
	}
	run(m, "/distribute now")
	if chat := entriesText(m.chats["moon-a-ui"]); !strings.Contains(chat, "usage: /distribute [--dry-run]") {
		t.Errorf("usage not shown:\n%s", chat)
	}
	// A session whose tasks can't distribute says so.
	m2, _ := delegateModel(&fakeDelegator{})
	run(m2, "/distribute")
	if chat := entriesText(m2.chats["moon-a-ui"]); !strings.Contains(chat, "tasks aren't available") {
		t.Errorf("no distributor:\n%s", chat)
	}
}
