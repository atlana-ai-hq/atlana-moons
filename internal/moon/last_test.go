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
}
