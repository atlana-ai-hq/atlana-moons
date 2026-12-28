package moon

import (
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Last is the newest thing a moon did, as its events say. The zero value is
// none known.
type Last struct {
	Kind EventKind `json:"kind"`           // a turn's start or end, a piece of reply, a tool or a question
	Tool string    `json:"tool,omitempty"` // the tool's name, for a tool or a question
	At   time.Time `json:"at"`             // when Kind happened
	Seen time.Time `json:"seen"`           // the newest event of any kind
}

// Answered is the event of a permission question that got its answer: the
// moon's state from now on and, when the call was allowed, the tool that runs.
func Answered(name string, s State, tool string, allow bool, at time.Time) Event {
	e := Event{Moon: name, Kind: EventState, State: s, At: at}
	if allow {
		e.Tool = &provider.ToolInfo{Name: tool}
	}
	return e
}

// After is l once e happened. A warning or a state change says nothing about
// what the moon is doing: it only moves Seen. The exception is an allowed
// question (see Answered): its tool runs from then on.
func (l Last) After(e Event) Last {
	l.Seen = e.At
	switch e.Kind {
	case EventTurnStart, EventDelta, EventTurnDone, EventCancelled, EventError, EventToolCall, EventToolResult, EventPermission:
		l.Kind, l.At, l.Tool = e.Kind, e.At, ""
		if e.Tool != nil {
			l.Tool = e.Tool.Name
		}
		if e.Perm != nil {
			l.Tool = e.Perm.Tool
		}
	case EventState:
		if e.Tool != nil && l.Kind == EventPermission { // else something newer happened: a quick tool ended
			l.Kind, l.At, l.Tool = EventToolCall, e.At, e.Tool.Name
		}
	}
	return l
}
