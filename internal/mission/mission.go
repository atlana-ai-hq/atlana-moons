// Package mission is what Mission Control shows, worked out from what the app
// already knows (docs/adr/0009-mission-control-shell.md). It is a pure,
// read-only projection: it imports no UI, provider, session, task or goal
// package, reads no file or Git, and changes nothing. What the app can't know
// is Unknown and what it hasn't read lately is Stale; neither is guessed.
package mission

import (
	"cmp"
	"slices"
	"time"
)

// Known says how far a value can be trusted. The zero value is Unknown, so a
// field nobody filled never looks like a fact.
type Known int

// Known values.
const (
	Unknown Known = iota
	Stale         // read, but not lately
	Current
)

// Fact is a value and how far it can be trusted.
type Fact[T any] struct {
	Value T
	Known Known
}

// Fresh is a fact read just now.
func Fresh[T any](v T) Fact[T] { return Fact[T]{Value: v, Known: Current} }

// Kind is what an agent is.
type Kind string

// Kinds. A template is a moon that takes tasks and chats; a task is one
// running instance of it.
const (
	KindOrchestrator Kind = "orchestrator"
	KindWatcher      Kind = "watcher"
	KindTemplate     Kind = "template"
	KindTask         Kind = "task"
)

// Status is what an agent is doing, in the view's words.
type Status string

// Statuses.
const (
	StatusUnknown     Status = "unknown"
	StatusIdle        Status = "idle"
	StatusWorking     Status = "working"
	StatusNeedsAnswer Status = "needs an answer" // its turn waits for a permission
	StatusReportReady Status = "report ready"    // a task that waits for its merge or a rejection
	StatusReported    Status = "reported"        // a task that reported and waits for nothing here
	StatusPaused      Status = "paused"
	StatusOverBudget  Status = "over budget"
	StatusFailed      Status = "failed"
	StatusApproved    Status = "approved"
	StatusCancelled   Status = "cancelled"
)

// Finished reports whether a task with this status is over.
func (s Status) Finished() bool { return s == StatusApproved || s == StatusCancelled }

// PauseReading is the last reading of who is paused. A session that can't read
// pauses leaves At zero.
type PauseReading struct {
	At time.Time
}

// AgentInput is a moon or a task as the app knows it.
type AgentInput struct {
	ID       string // a moon's name or a task's ID
	Kind     Kind
	Template string // a task's moon
	Provider string
	Role     string // "" when the file sets none
	Host     string // the worker machine a task runs on; "" here
	Turn     string // the moon's state: idle, running, waiting_approval, budget_exceeded, error
	Task     string // a task's status: working, reported, approved, cancelled, failed, paused
	Paused   bool   // as of Input.Pauses
}

// DecisionKind is what a person is asked.
type DecisionKind string

// Decision kinds.
const (
	DecideMerge      DecisionKind = "merge"
	DecidePlan       DecisionKind = "plan"
	DecideDelegation DecisionKind = "delegation"
	DecideMoon       DecisionKind = "moon"
	DecideGroup      DecisionKind = "group"
	DecidePermission DecisionKind = "permission"
	DecideScript     DecisionKind = "script"
)

// blocks reports whether a turn stands still until the answer.
func (k DecisionKind) blocks() bool { return k == DecidePermission || k == DecideScript }

// Decision is one answer the app waits for.
type Decision struct {
	ID    string // the runtime's ID, or the app's number for a question
	Kind  DecisionKind
	Actor string // who asks
	About string // a task or goal ID, a tool, a topic; "" when there is nothing to add
	Chat  string // the chat that answers it
	Seq   int    // the order they came in
}

// Input is what the app hands over.
type Input struct {
	Now       time.Time
	Host      string // the attached session's host; "" when local
	Agents    []AgentInput
	Decisions []Decision
	Pauses    PauseReading
}

// Agent is a moon or a task as the views show it.
type Agent struct {
	ID, Template, Provider, Role, Host string
	Kind                               Kind
	Status                             Status
	Paused                             Fact[bool]
	Waiting                            int // decisions its chat answers
}

// Provider is a provider the moons are set to use. Whether it or its models
// are ready isn't known here, so there is no field for it.
type Provider struct {
	Name  string
	Moons int
}

// State is everything the views draw.
type State struct {
	Host          string
	Orchestrators []Agent
	Active        []Agent // tasks that aren't over
	Finished      []Agent // tasks that are
	Templates     []Agent
	Watchers      []Agent
	Providers     []Provider
	Decisions     []Decision // the next one first
	// GoalProgress is steps done out of all. Protocol v12 doesn't carry it,
	// so it is Unknown until US-2.
	GoalProgress Fact[[2]int]
}

// StaleAfter is how old a reading of the pauses may be.
const StaleAfter = 10 * time.Second

// Project works the state out. The same input gives the same state, and the
// input isn't changed.
func Project(in Input) State {
	st := State{Host: in.Host, Decisions: slices.Clone(in.Decisions)}
	slices.SortStableFunc(st.Decisions, func(a, b Decision) int {
		if a.Kind.blocks() != b.Kind.blocks() {
			if a.Kind.blocks() {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Seq, b.Seq)
	})
	waiting := map[string]int{}
	merges := map[string]bool{}
	for _, d := range in.Decisions {
		waiting[d.Chat]++
		if d.Kind == DecideMerge {
			merges[d.About] = true
		}
	}
	pauses := Unknown
	if !in.Pauses.At.IsZero() {
		pauses = Current
		if in.Now.Sub(in.Pauses.At) > StaleAfter {
			pauses = Stale
		}
	}
	moons := map[string]int{}
	for _, a := range in.Agents {
		v := Agent{ID: a.ID, Kind: a.Kind, Template: a.Template, Provider: a.Provider, Role: a.Role, Host: a.Host, Waiting: waiting[a.ID]}
		if a.Kind != KindTask {
			v.Paused = Fact[bool]{Known: pauses, Value: a.Paused && pauses != Unknown}
			if a.Provider != "" {
				moons[a.Provider]++
			}
		}
		v.Status = status(a, v.Paused, merges[a.ID])
		switch {
		case a.Kind == KindOrchestrator:
			st.Orchestrators = append(st.Orchestrators, v)
		case a.Kind == KindWatcher:
			st.Watchers = append(st.Watchers, v)
		case a.Kind != KindTask:
			st.Templates = append(st.Templates, v)
		case v.Status.Finished():
			st.Finished = append(st.Finished, v)
		default:
			st.Active = append(st.Active, v)
		}
	}
	for name, n := range moons {
		st.Providers = append(st.Providers, Provider{Name: name, Moons: n})
	}
	slices.SortFunc(st.Providers, func(a, b Provider) int { return cmp.Compare(a.Name, b.Name) })
	return st
}

// status is one word for a turn's state and a task's. A live turn comes first:
// it is what is happening now.
func status(a AgentInput, paused Fact[bool], merge bool) Status {
	switch a.Turn {
	case "running":
		return StatusWorking
	case "waiting_approval":
		return StatusNeedsAnswer
	}
	if a.Kind == KindTask {
		switch a.Task {
		case "working":
			return StatusWorking
		case "reported":
			if merge {
				return StatusReportReady
			}
			return StatusReported
		case "approved":
			return StatusApproved
		case "cancelled":
			return StatusCancelled
		case "failed":
			return StatusFailed
		case "paused":
			return StatusPaused
		}
		return StatusUnknown
	}
	if paused.Value {
		return StatusPaused
	}
	switch a.Turn {
	case "idle":
		return StatusIdle
	case "budget_exceeded":
		return StatusOverBudget
	case "error":
		return StatusFailed
	}
	return StatusUnknown
}

// Agent finds a moon or task by its ID.
func (s State) Agent(id string) (Agent, bool) {
	for _, l := range [][]Agent{s.Orchestrators, s.Active, s.Templates, s.Watchers, s.Finished} {
		if i := slices.IndexFunc(l, func(a Agent) bool { return a.ID == id }); i >= 0 {
			return l[i], true
		}
	}
	return Agent{}, false
}
