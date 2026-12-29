package mission

import "time"

// What moons and tasks did, as the running moons keep it in memory
// (docs/adr/0012-engineering-views.md, items 8 to 15).

// ActivityRows is how many rows are kept of one agent, and shown at most.
const ActivityRows = 500

// ActivityEvent is what a row is about.
type ActivityEvent string

// Kinds of rows. A tool's call and its result are one row.
const (
	ActTurn     ActivityEvent = "turn"
	ActTool     ActivityEvent = "tool"
	ActQuestion ActivityEvent = "question"
	ActWarning  ActivityEvent = "warning"
)

// ActivityState is how far a turn or a tool call got.
type ActivityState string

// States. A question and a warning have none.
const (
	ActRunning   ActivityState = "running"
	ActDone      ActivityState = "done"
	ActFailed    ActivityState = "failed" // the provider said so; it says nothing about the task
	ActCancelled ActivityState = "cancelled"
	ActNoResult  ActivityState = "no_result" // its turn ended first
)

// ActivityRow is one line. Tool and Summary come from an agent.
type ActivityRow struct {
	Seq   int64         `json:"seq"` // its place; it never changes
	Rev   int64         `json:"rev"` // goes up when the row changes
	Agent string        `json:"agent"`
	Kind  ActivityEvent `json:"kind"`
	State ActivityState `json:"state,omitempty"`
	At    time.Time     `json:"at"`
	End   time.Time     `json:"end,omitzero"`
	// NoStart is set when only the end was seen: how long it took is unknown.
	NoStart bool   `json:"no_start,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Summary string `json:"summary,omitempty"` // the start of its input or text
}

// Took is how long it ran, when both ends were seen.
func (r ActivityRow) Took() (time.Duration, bool) {
	if r.NoStart || r.End.IsZero() {
		return 0, false
	}
	return max(r.End.Sub(r.At), 0), true
}

// ActivityRequest asks for the rows of an agent ("" is everyone) that changed
// after a revision, or for the text of one row.
type ActivityRequest struct {
	Agent string `json:"agent,omitempty"`
	Epoch int64  `json:"epoch,omitempty"` // of the page before
	After int64  `json:"after,omitempty"` // its Rev
	Row   int64  `json:"row,omitempty"`   // a Seq
}

// ActivityPage answers an ActivityRequest.
type ActivityPage struct {
	Since time.Time `json:"since"` // nothing from before is known
	// Epoch changes when rows went away in another way than by age: Rows is
	// then everything, and replaces what the reader had.
	Epoch int64         `json:"epoch"`
	Rev   int64         `json:"rev"`
	Rows  []ActivityRow `json:"rows,omitempty"`  // by Seq
	Older int           `json:"older,omitempty"` // rows not kept or not shown
	Text  *ActivityText `json:"text,omitempty"`  // of the row asked for
}

// ActivityText is a row's input and output, with known secrets cut out.
type ActivityText struct {
	Input    string `json:"input,omitempty"`
	InputCut int    `json:"input_cut,omitempty"` // bytes left out after Input
	Output   string `json:"output,omitempty"`
	Cut      int    `json:"cut,omitempty"`  // bytes left out between Output and Tail
	Tail     string `json:"tail,omitempty"` // the end of a long output
	Redacted bool   `json:"redacted,omitempty"`
	Gone     bool   `json:"gone,omitempty"` // no longer kept, to save memory
}

// MergeActivity is what a reader shows after page: rows it had, with the
// changed ones replaced and the oldest ones over the limit gone.
func MergeActivity(had []ActivityRow, epoch int64, page ActivityPage) []ActivityRow {
	if epoch != page.Epoch {
		had = nil
	}
	out := make([]ActivityRow, 0, len(had)+len(page.Rows))
	i := 0
	for _, r := range page.Rows { // both are in order
		for i < len(had) && had[i].Seq < r.Seq {
			out = append(out, had[i])
			i++
		}
		if i < len(had) && had[i].Seq == r.Seq {
			i++
		}
		out = append(out, r)
	}
	out = append(out, had[i:]...)
	return out[max(len(out)-ActivityRows, 0):]
}
