package mission

import "time"

// EvidenceRequest asks for the lists of saved runs and alerts, or for a page
// of one run (docs/adr/0012-engineering-views.md, items 23 and 24).
type EvidenceRequest struct {
	Run    string `json:"run,omitempty"`
	Log    bool   `json:"log,omitempty"` // its raw output instead of its result
	Offset int    `json:"offset,omitempty"`
}

// EvidencePage answers an EvidenceRequest: the lists, or Text for a run. A
// list that couldn't be read says why and doesn't hide the other.
type EvidencePage struct {
	Runs      []SavedRun `json:"runs,omitempty"`       // the newest first
	TotalRuns int        `json:"total_runs,omitempty"` // those kept, listed or not
	RunsErr   string     `json:"runs_err,omitempty"`

	Watcher    bool    `json:"watcher,omitempty"` // false: nobody writes alerts
	Alerts     []Alert `json:"alerts,omitempty"`  // the newest first
	MoreAlerts bool    `json:"more_alerts,omitempty"`
	AlertsErr  string  `json:"alerts_err,omitempty"`

	Text *RunText `json:"text,omitempty"`
}

// SavedRun is one kept result of an operation. It says what was true then.
type SavedRun struct {
	ID        string    `json:"id"`
	At        time.Time `json:"at"`
	Operation string    `json:"operation,omitempty"`
	Status    string    `json:"status,omitempty"`
	Task      string    `json:"task,omitempty"`   // "" is the project
	Commit    string    `json:"commit,omitempty"` // "" when the run doesn't say
	Dirty     bool      `json:"dirty,omitempty"`  // it saw uncommitted changes too
	Log       bool      `json:"log,omitempty"`    // it has raw output
	// Unreadable says why nothing else is known of it but At, its file's time.
	Unreadable string `json:"unreadable,omitempty"`
}

// RunText is a page of a run's result or raw output, which is untrusted.
type RunText struct {
	Text     string `json:"text"`
	Offset   int    `json:"offset,omitempty"`
	Next     int    `json:"next,omitempty"` // Offset of the next page; 0 for none
	Bytes    int    `json:"bytes"`          // of the whole text
	Complete bool   `json:"complete"`       // false: a piece was missing when it was saved
}
