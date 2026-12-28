package moon

import (
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

func TestLast(t *testing.T) {
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	var l Last
	l = l.After(Event{Kind: EventToolCall, Tool: &provider.ToolInfo{Name: "Bash"}, At: at})
	l = l.After(Event{Kind: EventWarning, At: at.Add(time.Second)}) // says nothing about what it does
	if want := (Last{Kind: EventToolCall, Tool: "Bash", At: at, Seen: at.Add(time.Second)}); l != want {
		t.Errorf("%+v", l)
	}
	l = l.After(Event{Kind: EventDelta, At: at.Add(2 * time.Second)})
	if l.Kind != EventDelta || l.Tool != "" || l.At != l.Seen {
		t.Errorf("%+v", l)
	}
	if l = l.After(Event{Kind: EventPermission, Perm: &provider.Permission{Tool: "Edit"}}); l.Tool != "Edit" {
		t.Errorf("%+v", l)
	}

	asked := Last{}.After(Event{Kind: EventPermission, Perm: &provider.Permission{Tool: "Bash"}, At: at})
	later := at.Add(10 * time.Minute)
	yes := Answered("m", Running, "Bash", true, later)
	if l = asked.After(yes); l != (Last{Kind: EventToolCall, Tool: "Bash", At: later, Seen: later}) {
		t.Errorf("allowed: %+v", l)
	}
	if l = asked.After(Answered("m", Running, "Bash", false, later)); l != (Last{Kind: EventPermission, Tool: "Bash", At: at, Seen: later}) {
		t.Errorf("denied: %+v", l)
	}
	done := asked.After(Event{Kind: EventToolResult, Tool: &provider.ToolInfo{Name: "Bash"}, At: later})
	if l = done.After(yes); l.Kind != EventToolResult { // the tool ended before the answer was told
		t.Errorf("late answer: %+v", l)
	}
}
