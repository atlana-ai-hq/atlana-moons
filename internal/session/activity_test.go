package session

import (
	"slices"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// A client sees what happened before it attached, and the same rows once when
// it attaches again.
func TestActivityFromTheServer(t *testing.T) {
	r := newRig(t)
	tool := func(k moon.EventKind, out string) moon.Event {
		return moon.Event{Moon: "moon-a", Kind: k, Tool: &provider.ToolInfo{ID: "1", Name: "Bash", Input: `{"command":"make"}`, Output: out}}
	}
	r.moon.events <- moon.Event{Moon: "moon-a", Kind: moon.EventTurnStart}
	r.moon.events <- tool(moon.EventToolCall, "")
	read := func(c *Remote, q mission.ActivityRequest) mission.ActivityPage {
		t.Helper()
		p, err := c.ActivityState().Activity(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	c := r.attach(t)
	var first mission.ActivityPage
	waitFor(t, func() bool { first = read(c, mission.ActivityRequest{}); return len(first.Rows) == 2 })
	if x := first.Rows[1]; x.Kind != mission.ActTool || x.State != mission.ActRunning || x.Summary != "make" || first.Since.IsZero() {
		t.Fatalf("page %+v", first)
	}
	r.moon.events <- tool(moon.EventToolResult, "built")
	var next mission.ActivityPage
	waitFor(t, func() bool {
		next = read(c, mission.ActivityRequest{Agent: "moon-a", Epoch: first.Epoch, After: first.Rev})
		return len(next.Rows) == 1
	})
	rows := mission.MergeActivity(first.Rows, first.Epoch, next)
	if p := read(c, mission.ActivityRequest{Row: rows[1].Seq}); p.Text == nil || p.Text.Output != "built" {
		t.Fatalf("text %+v", p.Text)
	}
	if _, err := c.ActivityState().Activity(t.Context(), mission.ActivityRequest{Row: 99}); err == nil {
		t.Error("an unknown row must be refused")
	}
	c.Close()
	again := read(r.attach(t), mission.ActivityRequest{})
	if !slices.EqualFunc(again.Rows, rows, func(a, b mission.ActivityRow) bool {
		return a.Seq == b.Seq && a.State == b.State && a.Summary == b.Summary
	}) {
		t.Errorf("again %+v\nwant  %+v", again.Rows, rows)
	}
	if len(r.moon.sent) != 0 {
		t.Error("reading sent something")
	}
}
