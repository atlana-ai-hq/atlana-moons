package goal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
}

// Ask is a plan waiting for the user, or the news that it doesn't wait
// any more (Done).
type Ask struct {
	ID    string `json:"id"`   // the approval's id
	Goal  string `json:"goal"` // the goal it becomes once approved
	Moon  string `json:"moon"` // the orchestrator
	Steps []Step `json:"steps"`
	Done  bool   `json:"done,omitempty"`
	Note  string `json:"note,omitempty"` // for the orchestrator's chat: what happened
}

// Planner answers the orchestrator's tool calls (US-42).
type Planner struct {
	Store Store
	Queue *approve.Queue
	Moon  string // the orchestrator
	// Templates lists the moons a step can use.
	Templates func() ([]Template, error)
	// Known says whether a step may use the moon named name.
	Known func(name string) error

	mu      sync.Mutex
	request string
	waiting []*waiter // oldest first
	updates chan Ask
}

type waiter struct {
	ask    Ask
	answer chan Plan
}

// Plan is the user's answer to a plan, and what propose_plan returns.
type Plan struct {
	Goal   string         `json:"goal_id,omitempty"`
	Answer approve.Answer `json:"answer"`
	Steps  []Step         `json:"steps,omitempty"`
	Note   string         `json:"note,omitempty"`
}

// NewPlanner makes a planner; set its fields before the first call.
func NewPlanner() *Planner { return &Planner{updates: make(chan Ask, 64)} }

// SetRequest is the user's message the orchestrator is working on: what a
// goal approved in this turn stores as its request.
func (p *Planner) SetRequest(text string) {
	p.mu.Lock()
	p.request = text
	p.mu.Unlock()
}

// Updates tells every plan that starts or stops waiting. One reader.
func (p *Planner) Updates() <-chan Ask { return p.updates }

// Waiting are the plans waiting for the user, oldest first.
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
	}
	return orchmcp.Errorf("unknown_tool", "unknown tool %q", r.Tool)
}

func (p *Planner) propose(ctx context.Context, input json.RawMessage) orchmcp.Result {
	var in struct {
		Steps []Step `json:"steps"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return orchmcp.Errorf(CodeInvalidPlan, "can't read the plan: %v", err)
	}
	steps, err := Check(in.Steps, p.Known)
	if err != nil {
		var e *Error
		if errors.As(err, &e) {
			return orchmcp.Errorf(e.Code, "%s", e.Message)
		}
		return orchmcp.Errorf(CodeInvalidPlan, "%v", err)
	}
	ask := Ask{Goal: NewID(), Moon: p.Moon, Steps: steps}
	a, _ := p.Queue.Ask(approve.KindPlan, "", ask.Goal, Summary(steps))
	ask.ID = a.ID
	if p.Queue.Auto() { // --auto-approve (US-41)
		if _, err := p.Queue.Answer(a.ID, approve.Yes, approve.ByAuto, ""); err != nil {
			return orchmcp.Errorf("unavailable", "%v", err)
		}
		plan := Plan{Goal: ask.Goal, Answer: approve.Yes, Steps: steps}
		if err := p.save(plan); err != nil {
			return orchmcp.Errorf("unavailable", "can't store the goal: %v", err)
		}
		ask.Done, ask.Note = true, i18n.Sprintf("auto-approved: %s %s", approve.KindPlan, Summary(steps))+"\n"+i18n.Sprintf("goal %s is stored", ask.Goal)
		p.tell(ask)
		return orchmcp.JSON(plan)
	}
	w := &waiter{ask: ask, answer: make(chan Plan, 1)}
	p.mu.Lock()
	p.waiting = append(p.waiting, w)
	p.mu.Unlock()
	p.tell(ask)
	select {
	case plan := <-w.answer:
		return orchmcp.JSON(plan)
	case <-ctx.Done():
		if p.take(ask.ID) == nil { // answered just now
			return orchmcp.JSON(<-w.answer)
		}
		p.Queue.Withdraw(ask.ID)
		done := ask
		done.Done, done.Note = true, i18n.T("the orchestrator stopped waiting; its plan is withdrawn")
		p.tell(done)
		return orchmcp.Errorf("cancelled", "the turn ended before the user answered")
	}
}

// take removes the waiting plan id.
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

// Answer answers the waiting plan id: yes stores it, edit stores steps
// instead, no stores nothing and gives the orchestrator note. The first
// answer wins; a later one is approval_gone.
func (p *Planner) Answer(id string, ans approve.Answer, note string, steps []Step) error {
	p.mu.Lock()
	var w *waiter
	for _, x := range p.waiting {
		if x.ask.ID == id {
			w = x
		}
	}
	p.mu.Unlock()
	if w == nil {
		return &approve.Error{Code: approve.CodeGone, Message: i18n.T("nothing to approve")}
	}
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
		if strings.TrimSpace(note) == "" {
			return i18n.New("say why, so the orchestrator can do better: /reject <text>")
		}
		plan.Goal = ""
	default:
		return fmt.Errorf("unknown answer %q", ans)
	}
	if p.take(id) == nil { // answered elsewhere, or withdrawn
		return &approve.Error{Code: approve.CodeGone, Message: i18n.T("nothing to approve")}
	}
	var err error
	if plan.Answer != approve.No {
		if err = p.save(plan); err != nil { // the orchestrator hears it, and may propose again
			plan = Plan{Answer: approve.No, Note: "moons couldn't store the goal: " + err.Error()}
		}
	}
	if _, lerr := p.Queue.Answer(id, ans, approve.ByUser, note); err == nil {
		err = lerr
	}
	w.answer <- plan
	done := w.ask
	done.Done = true
	p.tell(done)
	return err
}

func (p *Planner) save(plan Plan) error {
	p.mu.Lock()
	req := p.request
	p.mu.Unlock()
	return p.Store.Save(Goal{ID: plan.Goal, Orchestrator: p.Moon, Request: req, Steps: plan.Steps, Status: Running})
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
