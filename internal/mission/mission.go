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
// pauses itself leaves At zero; the overview's pauses are used then.
type PauseReading struct {
	At time.Time
}

// AgentInput is a moon or a task as the app knows it.
type AgentInput struct {
	ID       string // a moon's name or a task's ID
	Kind     Kind
	Template string // a task's moon
	Provider string
	Model    string // "" when the file sets none
	Role     string // "" when the file sets none
	Host     string // the worker machine a task runs on; "" here
	Turn     string // the moon's state: idle, running, waiting_approval, budget_exceeded, error
	Task     string // a task's status: working, reported, approved, cancelled, failed, paused
	Paused   bool   // as of Input.Pauses
	Facts    TaskFacts
	Last     LastEvent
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
	DecideGate       DecisionKind = "gate" // of a workflow; comes from the overview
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
	// Run and Question are a gate's: its run, whose step is About and whose
	// workflow is Actor, and what it asks ("" when that can't be read).
	Run, Question string
	Known         Known // Stale when it may have been answered already
}

// Input is what the app hands over.
type Input struct {
	Now       time.Time
	Host      string // the attached session's host; "" when local
	Agents    []AgentInput
	Decisions []Decision
	Pauses    PauseReading
	Overview  Overview        // the last one read; the zero value is none
	GateSeq   map[string]int  // the Seq of each gate's request ID
	Answered  map[string]bool // request IDs of gates answered since that reading
}

// Agent is a moon or a task as the views show it.
type Agent struct {
	ID, Template, Provider, Model, Role, Host string
	Kind                                      Kind
	Status                                    Status
	Paused                                    Fact[bool]
	Waiting                                   int // decisions its chat answers
	Activity                                  Activity
	Facts                                     TaskFacts
	// Goal and Step are the goal step a task works for, from recorded IDs
	// only. Step is 0 when the goal doesn't name the task (any more).
	Goal string
	Step int
}

// Part is a section of the overview and how far it can be trusted. Unknown
// ones can still have Items: the records that could be read.
type Part[T any] struct {
	Known Known
	Err   string // why it is Unknown, when a record couldn't be read
	Items []T
	More  int // older ones left out
}

// GoalView is a goal and its steps, counted.
type GoalView struct {
	Goal
	Approved, Skipped int // of len(Steps)
}

// Open reports whether the goal is proposed or running.
func (g GoalView) Open() bool { return g.Status == "proposed" || g.Status == "running" }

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
	Records       Known      // of the last overview: Unknown when none was read
	ReadAt        time.Time
	Goals         Part[GoalView]
	Runs          Part[Run]
	Alerts        Part[Alert]
	Budget        Fact[Budget]
}

// StaleAfter is how old a reading may be.
const StaleAfter = 10 * time.Second

// Project works the state out. The same input gives the same state, and the
// input isn't changed.
func Project(in Input) State {
	st := State{Host: in.Host, Decisions: slices.Clone(in.Decisions)}
	for i := range st.Decisions {
		st.Decisions[i].Known = Current // the app holds these itself
	}
	fresh := reading(in.Overview.At, in.Now)
	st.Records, st.ReadAt = fresh, in.Overview.At
	goals := part(in.Overview.Goals, fresh)
	st.Goals = Part[GoalView]{Known: goals.Known, Err: goals.Err, More: goals.More}
	steps := map[string]Agent{}
	for _, g := range goals.Items {
		v := GoalView{Goal: g}
		for _, s := range g.Steps {
			switch s.Status {
			case "done":
				v.Approved++
			case "skipped":
				v.Skipped++
			}
			if s.Task != "" {
				steps[s.Task] = Agent{Goal: g.ID, Step: s.N}
			}
		}
		st.Goals.Items = append(st.Goals.Items, v)
	}
	st.Runs, st.Alerts = part(in.Overview.Runs, fresh), part(in.Overview.Alerts, fresh)
	if b := part(in.Overview.Budget, fresh); len(b.Items) > 0 {
		st.Budget = Fact[Budget]{Value: b.Items[0], Known: b.Known}
	}
	for _, r := range st.Runs.Items {
		for _, s := range r.Steps {
			if s.Status == "waiting" && s.Approval != "" && !in.Answered[s.Approval] {
				st.Decisions = append(st.Decisions, Decision{ID: s.Approval, Kind: DecideGate, Actor: r.Workflow, About: s.ID, Chat: r.Chat, Seq: in.GateSeq[s.Approval], Run: r.ID, Question: s.Question, Known: fresh})
			}
		}
	}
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
	for _, d := range st.Decisions {
		waiting[d.Chat]++
		if d.Kind == DecideMerge {
			merges[d.About] = true
		}
	}
	pauses, paused := reading(in.Pauses.At, in.Now), map[string]Known{}
	own := pauses != Unknown // AgentInput.Paused is of that reading
	if !own {
		p := part(in.Overview.Pauses, fresh)
		pauses = p.Known
		for _, x := range p.Items { // known even when another moon's pause can't be read
			paused[x.Moon] = fresh
		}
	}
	moons := map[string]int{}
	for _, a := range in.Agents {
		v := Agent{ID: a.ID, Kind: a.Kind, Template: a.Template, Provider: a.Provider, Model: a.Model, Role: a.Role, Host: a.Host, Waiting: waiting[a.ID], Activity: activity(a.Turn, a.Last, in.Now), Facts: a.Facts}
		if a.Kind == KindTask {
			v.Goal, v.Step = steps[a.ID].Goal, steps[a.ID].Step
			if v.Goal == "" && a.Facts.ParentKind == "goal" {
				v.Goal = a.Facts.Parent
			}
		}
		if a.Kind != KindTask {
			v.Paused = Fact[bool]{Known: pauses, Value: a.Paused && own}
			if k, ok := paused[a.ID]; ok {
				v.Paused = Fact[bool]{Known: k, Value: true}
			}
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

// reading is how far a reading made at can be trusted now.
func reading(at, now time.Time) Known {
	switch {
	case at.IsZero():
		return Unknown
	case now.Sub(at) > StaleAfter:
		return Stale
	}
	return Current
}

// part is s as read then; Unknown when not every record could be read.
func part[T any](s Section[T], fresh Known) Part[T] {
	p := Part[T]{Known: fresh, Err: s.Err, Items: s.Items, More: s.More}
	if !s.Read {
		p.Known = Unknown
	}
	return p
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
