package mission

import "time"

// EventKind is what a moon's newest event was, in this package's words.
type EventKind string

// Event kinds.
const (
	EventStarted    EventKind = "started" // the turn
	EventReply      EventKind = "reply"   // a piece of it
	EventToolCall   EventKind = "tool call"
	EventToolResult EventKind = "tool result"
	EventQuestion   EventKind = "question" // a permission
	EventEnded      EventKind = "ended"    // the turn, however it ended
)

// LastEvent is the newest thing a moon did. The zero value is none known.
type LastEvent struct {
	Kind EventKind
	Tool string    // for a tool call
	At   time.Time // when Kind happened
	Seen time.Time // the newest event of any kind
}

// ActivityKind is what a turn is doing, as its events say.
type ActivityKind string

// Activities. The zero value is for an agent with no live turn: its status
// says everything.
const (
	ActivityNone     ActivityKind = ""
	ActivityUnknown  ActivityKind = "unknown"
	ActivityQuestion ActivityKind = "question"
	ActivityTool     ActivityKind = "tool"
	ActivityReplying ActivityKind = "replying"
	ActivityNoOutput ActivityKind = "no output"
)

// QuietAfter is how long without an event is worth saying.
const QuietAfter = time.Minute

// Activity is what a live turn is doing. It comes from the events alone: it
// never says that a worker is stuck or thinking.
type Activity struct {
	Kind  ActivityKind
	Tool  string        // for ActivityTool
	For   time.Duration // how long the tool has been without a result
	Quiet time.Duration // time without any event, once it is QuietAfter; else 0
}

func activity(turn string, l LastEvent, now time.Time) Activity {
	switch turn {
	case "waiting_approval":
		return Activity{Kind: ActivityQuestion} // it waits for you: silence says nothing
	case "running":
	default:
		return Activity{}
	}
	a := Activity{Kind: ActivityUnknown}
	switch l.Kind {
	case EventToolCall:
		a.Kind, a.Tool, a.For = ActivityTool, l.Tool, max(now.Sub(l.At), 0)
	case EventReply:
		a.Kind = ActivityReplying
	case EventStarted, EventToolResult, EventQuestion: // the question was answered: the turn runs
		a.Kind = ActivityNoOutput
	default: // none known, or only of the turn before
		return a
	}
	if q := now.Sub(l.Seen); q >= QuietAfter {
		a.Quiet = q
	}
	return a
}
