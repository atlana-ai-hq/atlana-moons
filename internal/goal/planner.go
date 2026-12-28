package goal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
)

// Template is a moon a step can use, as list_templates shows it.
type Template struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	Access   string `json:"access"`
	Provider string `json:"provider"`
	Purpose  string `json:"purpose"`
	// Kind is "worker" for a moon whose step is a task, "orchestrator" for
	// one whose step is a sub-goal (US-52).
	Kind string `json:"kind"`
}

// Template kinds.
const (
	KindWorker       = "worker"
	KindOrchestrator = "orchestrator"
)

// Ask kinds: what the orchestrator waits for the user on.
const (
	KindPlan     = "plan"     // propose_plan (US-42)
	KindDelegate = "delegate" // delegate (US-43)
	KindNote     = "note"     // no answer: news for the orchestrator's chat
)

// Rest answers a delegation: this one, and every later one of its goal
// (/approve-rest, US-43).
const Rest approve.Answer = "rest"

// Ask is something waiting for the user in the orchestrator's chat, or the
// news that it doesn't wait any more (Done). A note is only news.
type Ask struct {
	ID      string `json:"id"` // the approval's id
	Kind    string `json:"kind"`
	Goal    string `json:"goal"`
	Moon    string `json:"moon"`              // the orchestrator
	Steps   []Step `json:"steps"`             // a plan's steps; a delegation's one step
	Changed bool   `json:"changed,omitempty"` // a delegation that isn't the plan's step as it was
	// A proposed moon (US-44), and whether a moon has its name already.
	Proposal *MoonProposal `json:"proposal,omitempty"`
	Clash    bool          `json:"clash,omitempty"`
	Done     bool          `json:"done,omitempty"`
	Note     string        `json:"note,omitempty"`   // for the orchestrator's chat: what happened
	Parent   string        `json:"parent,omitempty"` // a sub-goal's plan: its parent goal (US-52)
}

// TaskInfo is what task_status returns.
type TaskInfo struct {
	Status  string   `json:"status"`
	Report  string   `json:"report"`
	Commits []string `json:"commits"`
	Goal    string   `json:"-"` // the goal it is a step of; "" for the user's
}

// Planner answers the orchestrator's tool calls (US-42) and runs its goals
// (US-43).
type Planner struct {
	Store Store
	Queue *approve.Queue
	Moon  string // the orchestrator
	// Templates lists the moons a step can use.
	Templates func() ([]Template, error)
	// Known says whether a step may use the moon named name.
	Known func(name string) error
	// Start starts a task of template on prompt, as a step of goal.
	Start func(ctx context.Context, goal, template, prompt string) (taskID string, err error)
	// Task describes a task, for task_status.
	Task func(id string) (TaskInfo, error)
	// Notify gives the orchestrator a turn, once it is free.
	Notify func(text string)
	// Later calls f once the orchestrator is free, until f says it is ready;
	// a text f returns becomes a turn. nil: a goal closes with its last
	// step's approval, whatever was asked for.
	Later func(f func() (text string, ready bool))
	// Closed hears of a goal that closed after its last approval, and that
	// approval's task ("" when it was a sub-goal); nil for nobody.
	Closed func(goal, task string)
	// Exists says whether a moon named name exists (US-44).
	Exists func(name string) bool
	// WriteMoon writes a proposed moon as it is (US-44).
	WriteMoon func(MoonProposal) (string, error)
	// AddWatcher writes a read-only watcher named name; ErrExists when the
	// project has one, or the name is taken (US-45).
	AddWatcher func(name string) error
	// DefaultBudget is moons.yaml tasks.goal_budget: the budget of a goal
	// whose /goal gave none (US-49); 0 means none.
	DefaultBudget int
	// Tree reaches the other orchestrators' goals (US-52); nil: no
	// sub-goals.
	Tree Tree

	mu      sync.Mutex
	request string
	budget  int       // from /goal --budget, for the next goal approved
	waiting []*waiter // oldest first
	updates chan Ask

	gmu   sync.Mutex // one change to a goal at a time
	holds map[string]*hold
}

type waiter struct {
	ask    Ask
	answer chan orchmcp.Result
}

// Plan is the user's answer to a plan, and what propose_plan returns.
type Plan struct {
	Goal   string         `json:"goal_id,omitempty"`
	Answer approve.Answer `json:"answer"`
	Steps  []Step         `json:"steps,omitempty"`
	Note   string         `json:"note,omitempty"`
}

// NewPlanner makes a planner; set its fields before the first call.
func NewPlanner() *Planner {
	return &Planner{updates: make(chan Ask, 64)}
}

// SetRequest is the user's message the orchestrator is working on: what a
// goal approved in this turn stores as its request.
func (p *Planner) SetRequest(text string) {
	p.mu.Lock()
	p.request = text
	p.mu.Unlock()
}

// SetBudget is /goal --budget: the next goal approved gets tokens as its
// budget, instead of DefaultBudget. 0 goes back to the default.
func (p *Planner) SetBudget(tokens int) {
	p.mu.Lock()
	p.budget = tokens
	p.mu.Unlock()
}

// Updates tells every ask that starts or stops waiting, and every note.
// One reader.
func (p *Planner) Updates() <-chan Ask { return p.updates }

// Waiting are the asks waiting for the user, oldest first.
func (p *Planner) Waiting() []Ask {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Ask, len(p.waiting))
	for i, w := range p.waiting {
		out[i] = w.ask
	}
	return out
}

func (p *Planner) tell(a Ask) {
	select {
	case p.updates <- a:
	default: // nobody reads: Waiting still has it
	}
}

// note tells the orchestrator's chat something that needs no answer.
func (p *Planner) note(goal, text string) {
	p.tell(Ask{Kind: KindNote, Goal: goal, Moon: p.Moon, Done: true, Note: text})
}

func (p *Planner) notify(text string) {
	if p.Notify != nil {
		p.Notify(text)
	}
}

// Handle answers one tool call.
func (p *Planner) Handle(ctx context.Context, r orchmcp.Request) orchmcp.Result {
	switch r.Tool {
	case orchmcp.ToolListTemplates:
		ts, err := p.Templates()
		if err != nil {
			return orchmcp.Errorf("unavailable", "%v", err)
		}
		if ts == nil {
			ts = []Template{}
		}
		return orchmcp.JSON(ts)
	case orchmcp.ToolProposePlan:
		return p.propose(ctx, r.Input)
	case orchmcp.ToolDelegate:
		return p.delegate(ctx, r.Input)
	case orchmcp.ToolTaskStatus:
		return p.taskStatus(r.Input)
	case orchmcp.ToolProposeMoon:
		return p.proposeMoon(ctx, r.Input)
	case orchmcp.ToolAddWatcher:
		return p.addWatcher(r.Input)
	}
	return orchmcp.Errorf("unknown_tool", "unknown tool %q", r.Tool)
}

// wait queues ask for the user and blocks until it is answered, or the
// caller goes (the turn was cancelled).
func (p *Planner) wait(ctx context.Context, ask Ask) orchmcp.Result {
	w := &waiter{ask: ask, answer: make(chan orchmcp.Result, 1)}
	p.mu.Lock()
	p.waiting = append(p.waiting, w)
	p.mu.Unlock()
	p.tell(ask)
	select {
	case res := <-w.answer:
		return res
	case <-ctx.Done():
		if p.take(ask.ID) == nil { // answered just now
			return <-w.answer
		}
		p.Queue.Withdraw(ask.ID)
		done := ask
		done.Done, done.Note = true, i18n.T("the orchestrator stopped waiting; its request is withdrawn")
		p.tell(done)
		return orchmcp.Errorf("cancelled", "the turn ended before the user answered")
	}
}

func (p *Planner) propose(ctx context.Context, input json.RawMessage) orchmcp.Result {
	var in struct {
		Goal  string `json:"goal_id"` // a sub-goal given to this orchestrator (US-52)
		Steps []Step `json:"steps"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return orchmcp.Errorf(CodeInvalidPlan, "can't read the plan: %v", err)
	}
	steps, err := Check(in.Steps, p.Known)
	if err != nil {
		return errResult(err)
	}
	ask := Ask{Kind: KindPlan, Goal: NewID(), Moon: p.Moon, Steps: steps}
	if in.Goal != "" {
		g, err := p.goalFor(in.Goal)
		if err == nil && (g.Parent == nil || g.Status != Proposed) {
			err = &Error{CodeUnknownGoal, fmt.Sprintf("goal %s isn't a sub-goal waiting for its plan; leave goal_id out for the user's goal", in.Goal)}
		}
		if err != nil {
			return errResult(err)
		}
		ask.Goal, ask.Parent = g.ID, g.Parent.Goal
	}
	ask.ID = p.Queue.Add(approve.KindPlan, "", ask.Goal, Summary(steps)).ID
	if p.Queue.Auto() { // --auto-approve (US-41)
		if _, err := p.Queue.Answer(ask.ID, approve.Yes, approve.ByAuto, ""); err != nil {
			return orchmcp.Errorf("unavailable", "%v", err)
		}
		plan := Plan{Goal: ask.Goal, Answer: approve.Yes, Steps: steps}
		if err := p.save(plan); err != nil {
			return orchmcp.Errorf("unavailable", "can't store the goal: %v", err)
		}
		p.note(ask.Goal, i18n.Sprintf("auto-approved: %s %s", approve.KindPlan, Summary(steps))+"\n"+i18n.Sprintf("goal %s is stored", ask.Goal))
		return orchmcp.JSON(plan)
	}
	return p.wait(ctx, ask)
}

func errResult(err error) orchmcp.Result {
	var e *Error
	if errors.As(err, &e) {
		return orchmcp.Errorf(e.Code, "%s", e.Message)
	}
	return orchmcp.Errorf(CodeInvalidPlan, "%v", err)
}

// take removes the waiting ask id.
func (p *Planner) take(id string) *waiter {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, w := range p.waiting {
		if w.ask.ID == id {
			p.waiting = append(p.waiting[:i:i], p.waiting[i+1:]...)
			return w
		}
	}
	return nil
}

func (p *Planner) find(id string) *waiter {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := slices.IndexFunc(p.waiting, func(w *waiter) bool { return w.ask.ID == id })
	if i < 0 {
		return nil
	}
	return p.waiting[i]
}

func gone() error {
	return &approve.Error{Code: approve.CodeGone, Message: i18n.T("nothing to approve")}
}

// Answer answers the waiting ask id. A plan: yes stores it, edit stores
// steps instead, no stores nothing and gives the orchestrator note. A
// delegation: yes starts its task, Rest also approves the goal's later
// ones, no gives the orchestrator note. The first answer wins; a later one
// is approval_gone.
func (p *Planner) Answer(ctx context.Context, id string, ans approve.Answer, note string, steps []Step) error {
	w := p.find(id)
	if w == nil {
		return gone()
	}
	if ans == approve.No && strings.TrimSpace(note) == "" {
		return i18n.New("say why, so the orchestrator can do better: /reject <text>")
	}
	switch w.ask.Kind {
	case KindDelegate:
		return p.answerDelegate(ctx, w, ans, note)
	case KindMoon:
		return p.answerMoon(w, ans, note)
	default:
		return p.answerPlan(w, ans, note, steps)
	}
}

func (p *Planner) answerPlan(w *waiter, ans approve.Answer, note string, steps []Step) error {
	plan := Plan{Goal: w.ask.Goal, Answer: ans, Note: note}
	switch ans {
	case approve.Yes:
		plan.Steps = w.ask.Steps
	case approve.Edit:
		s, err := Check(steps, p.Known)
		if err != nil {
			return err
		}
		plan.Steps = s
	case approve.No:
		plan.Goal = ""
	case Rest:
		return i18n.New("/approve-rest answers a delegation; a plan takes /approve, /edit or /reject")
	default:
		return fmt.Errorf("unknown answer %q", ans)
	}
	if p.take(w.ask.ID) == nil { // answered elsewhere, or withdrawn
		return gone()
	}
	var err error
	if plan.Answer != approve.No {
		if err = p.save(plan); err != nil { // the orchestrator hears it, and may propose again
			plan = Plan{Answer: approve.No, Note: "moons couldn't store the goal: " + err.Error()}
		}
	}
	if _, lerr := p.Queue.Answer(w.ask.ID, ans, approve.ByUser, note); err == nil {
		err = lerr
	}
	p.finish(w, orchmcp.JSON(plan))
	return err
}

// finish gives the waiting call its result and tells the views.
func (p *Planner) finish(w *waiter, res orchmcp.Result) {
	done := w.ask
	done.Done = true
	p.tell(done)
	w.answer <- res
}

func (p *Planner) save(plan Plan) error {
	p.gmu.Lock()
	defer p.gmu.Unlock()
	if g, err := p.goalFor(plan.Goal); err == nil && g.Parent != nil { // a sub-goal's plan (US-52)
		if g.Status != Proposed {
			return i18n.Errorf("goal %s is %s already", g.ID, g.Status)
		}
		g.Steps, g.Status = plan.Steps, Running
		return p.Store.Save(g)
	}
	p.mu.Lock()
	req, budget := p.request, p.budget
	p.budget = 0
	p.mu.Unlock()
	if budget == 0 {
		budget = p.DefaultBudget
	}
	return p.Store.Save(Goal{ID: plan.Goal, Orchestrator: p.Moon, Request: req, Steps: plan.Steps, Status: Running, Budget: budget})
}

// Summary is a plan in one line, for the approval log.
func Summary(steps []Step) string {
	titles := make([]string, len(steps))
	for i, s := range steps {
		titles[i] = s.Title
	}
	line := strings.Join(titles, "; ")
	if r := []rune(line); len(r) > 120 {
		line = string(r[:119]) + "…"
	}
	return fmt.Sprintf("%d steps: %s", len(steps), line)
}
