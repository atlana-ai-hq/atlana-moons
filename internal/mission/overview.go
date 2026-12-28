package mission

import "time"

// Overview is what moons' records say about the project: its goals, workflow
// runs, budget, pauses and alerts (docs/adr/0010-mission-overview-protocol.md).
// It is always whole: a new one replaces the one before. The app fills it and
// an attached terminal gets the same struct, so nothing here is worked out.
type Overview struct {
	// At is when it was read. An attached terminal sets it to when it heard
	// of the reading, on its own clock.
	At     time.Time       `json:"at"`
	Goals  Section[Goal]   `json:"goals"`
	Runs   Section[Run]    `json:"runs"`
	Budget Section[Budget] `json:"budget"` // one item
	Pauses Section[Pause]  `json:"pauses"` // only the paused moons
	Alerts Section[Alert]  `json:"alerts"` // newest last
}

// Section is one part of an overview. The zero value is unread, so a part
// nobody filled never looks like "there are none".
type Section[T any] struct {
	Read  bool   `json:"read"`            // every record was read; Items may be short otherwise
	Err   string `json:"err,omitempty"`   // why not
	Items []T    `json:"items,omitempty"` // what could be read
	More  int    `json:"more,omitempty"`  // older ones left out
}

// Goal is a goal and its plan.
type Goal struct {
	ID           string `json:"id"`
	Orchestrator string `json:"orchestrator"`
	Request      string `json:"request"` // its start
	Status       string `json:"status"`  // proposed, running, done, stopped
	StopReason   string `json:"stop_reason,omitempty"`
	Budget       int    `json:"budget,omitempty"` // tokens; 0 is none
	Spent        int    `json:"spent,omitempty"`
	Parent       string `json:"parent,omitempty"` // the goal it is a step of
	ParentStep   int    `json:"parent_step,omitempty"`
	Steps        []Step `json:"steps"`
}

// Step is a step of a goal.
type Step struct {
	N        int    `json:"n"`
	Title    string `json:"title"`
	Moon     string `json:"moon"`
	Status   string `json:"status"` // planned, delegated, done, skipped
	Task     string `json:"task,omitempty"`
	Goal     string `json:"goal,omitempty"` // its sub-goal
	Failures int    `json:"failures,omitempty"`
}

// Run is a workflow run.
type Run struct {
	ID       string    `json:"id"`
	Workflow string    `json:"workflow"`
	Chat     string    `json:"chat,omitempty"` // where it was started
	Status   string    `json:"status"`         // running, waiting, done, failed, stopped, cancelled
	Steps    []RunStep `json:"steps"`
}

// RunStep is a step of a workflow run.
type RunStep struct {
	ID     string `json:"id"`
	Status string `json:"status"` // pending, running, waiting, done, failed, blocked, unknown, cancelled
	Task   string `json:"task,omitempty"`
	Code   string `json:"code,omitempty"` // why it stopped
	Note   string `json:"note,omitempty"`
	// Approval is the request ID of a gate that waits for a person, and
	// Question what it asks; "" when its definition can't be read.
	Approval string `json:"approval,omitempty"`
	Question string `json:"question,omitempty"`
}

// Budget is the project's budget. A cap of 0 is none.
type Budget struct {
	Tokens    int    `json:"tokens"`
	Estimated int    `json:"estimated,omitempty"` // the part of Tokens that is a guess
	Calls     int    `json:"calls"`
	MaxTokens int    `json:"max_tokens,omitempty"`
	MaxCalls  int    `json:"max_calls,omitempty"`
	Stopped   bool   `json:"stopped,omitempty"` // no call is made after repeated rate limits
	Reason    string `json:"reason,omitempty"`
}

// Pause is a paused moon.
type Pause struct {
	Moon   string `json:"moon"`
	By     string `json:"by"`
	Reason string `json:"reason,omitempty"` // never the secret itself
}

// Alert is what the watcher found; Summary never quotes a secret.
type Alert struct {
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	Rule     string    `json:"rule"`
	Severity string    `json:"severity"`
	Moon     string    `json:"moon"`
	Task     string    `json:"task,omitempty"`
	Summary  string    `json:"summary"`
	Action   string    `json:"action"`
}

// TaskFacts is what a task's record says about it besides its status
// (docs/adr/0010-mission-overview-protocol.md).
type TaskFacts struct {
	ParentKind string    `json:"parent_kind,omitempty"` // who delegated it: user, goal, plan, fix or workflow
	Parent     string    `json:"parent,omitempty"`      // that goal, stream, task or run
	Commit     string    `json:"commit,omitempty"`      // what approving it would merge; "" when unknown
	Approval   string    `json:"approval,omitempty"`    // the merge approval that waits, if one does
	Created    time.Time `json:"created,omitzero"`
	Updated    time.Time `json:"updated,omitzero"`
	Request    string    `json:"request,omitempty"`   // the start of what it was asked
	File       string    `json:"file,omitempty"`      // one of the files its commits changed
	Files      int       `json:"files,omitempty"`     // how many they are; 0 when unknown or none
	Unchanged  bool      `json:"unchanged,omitempty"` // it has no commit of its own
}
