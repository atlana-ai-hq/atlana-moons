package moon

import "time"

// Last is the newest thing a moon did, as its events say. The zero value is
// none known.
type Last struct {
	Kind EventKind `json:"kind"`           // a turn's start or end, a piece of reply, a tool or a question
	Tool string    `json:"tool,omitempty"` // the tool's name, for a tool or a question
	At   time.Time `json:"at"`             // when Kind happened
	Seen time.Time `json:"seen"`           // the newest event of any kind
}

// After is l once e happened. A warning or a state change says nothing about
// what the moon is doing: it only moves Seen.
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
	}
	return l
}
