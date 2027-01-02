package goal

// A goal stays open while a step its orchestrator asked for has no answer
// yet, even when every step it has is approved: that step isn't in goal.json
// before a person approves it. Once the orchestrator's turn is over, a goal
// with nothing left closes. Until then a rejected step can come back changed.

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// hold is why a goal may not close yet. Kept in memory: a request doesn't
// outlive the app either, and Restore closes what the last run left open.
type hold struct {
	asking int    // delegate calls that aren't over
	queued bool   // settle runs once the orchestrator is free
	failed bool   // the last step approved didn't start
	said   string // the approvals the orchestrator hasn't heard of
	report string // and their reports
	task   string // the last one's task
}

// asking keeps goal id open until asked. The caller holds the goal lock.
func (p *Planner) asking(id string) {
	if p.Later == nil {
		return
	}
	h := p.holds[id]
	if h == nil {
		h = &hold{}
		if p.holds == nil {
			p.holds = map[string]*hold{}
		}
		p.holds[id] = h
	}
	h.asking++
	h.failed = false // this request replaces the step that didn't start
}

// asked says a delegate call of goal id is over, whatever came of it.
func (p *Planner) asked(id string) {
	if p.Later == nil {
		return
	}
	p.gmu.Lock()
	h := p.holds[id]
	h.asking--
	queue := !h.queued
	h.queued = true
	p.gmu.Unlock()
	if queue {
		p.Later(func() (string, bool) { return p.settle(id) })
	}
}

// started records whether goal id's approved step started. A step that has a
// task already, because it was asked for twice, changes nothing. The caller
// holds the goal lock.
func (p *Planner) started(id string, err error) {
	var e *Error
	if errors.As(err, &e) && e.Code == CodeStepBusy {
		return
	}
	if h := p.holds[id]; h != nil {
		h.failed = err != nil
	}
}

// waits reports whether g, whose steps are all done, must stay open for now.
// The orchestrator hears said and report later, from settle.
func (p *Planner) waits(g Goal, said, report, task string) bool {
	h := p.holds[g.ID]
	if h == nil || h.asking == 0 && !h.queued {
		return false
	}
	h.said += said
	h.report += report + "\n"
	h.task = task
	return true
}

// closes reports whether nothing of g is left: every step is done, and none
// a person approved failed to start.
func (p *Planner) closes(g Goal) bool {
	h := p.holds[g.ID]
	return len(g.Steps) > 0 && p.allDone(g) && (h == nil || !h.failed)
}

// next tells the orchestrator how g, which isn't done, goes on.
func (p *Planner) next(g Goal, normal string) string {
	switch {
	case g.Status == Stopped:
		return "The goal is still stopped: ask the user before you delegate again.\n"
	case p.allDone(g):
		return "A step the user approved didn't start, so the goal isn't done: call delegate for it again, or ask the user.\n"
	}
	still := running(g)
	switch {
	case still == "":
		return normal
	case slices.ContainsFunc(g.Steps, func(s Step) bool { return s.Status == Planned }):
		return normal + still + "Delegate now only what doesn't need their results.\n"
	}
	return still + "No planned step is left to start: call delegate only if this report needs a new one, and otherwise end your turn. You get another when they are over.\n"
}

// running names g's steps that are under way, for the orchestrator; "" when
// there is none.
func running(g Goal) string {
	var on []string
	for _, s := range g.Steps {
		switch {
		case s.Status != Delegated:
		case s.GoalID != "":
			on = append(on, fmt.Sprintf("step %d (sub-goal %s)", s.N, s.GoalID))
		default:
			on = append(on, fmt.Sprintf("step %d (task %s)", s.N, s.TaskID))
		}
	}
	if len(on) == 0 {
		return ""
	}
	return "Still running: " + strings.Join(on, ", ") + ".\n"
}

const writeNext = "Write the next step's prompt from its report and call delegate, or change the plan if the report says so.\n"

// settle closes goal id if nothing of it is left, and returns what the
// orchestrator has to hear. It isn't ready while a delegate call runs.
func (p *Planner) settle(id string) (text string, ready bool) {
	p.gmu.Lock()
	h := p.holds[id]
	if h == nil {
		p.gmu.Unlock()
		return "", true
	}
	if h.asking > 0 {
		p.gmu.Unlock()
		return "", false
	}
	said, report, task := h.said, h.report, h.task
	h.queued, h.said, h.report, h.task = false, "", "", ""
	g, err := p.goalFor(id)
	if err != nil {
		delete(p.holds, id)
		p.gmu.Unlock()
		return "", true
	}
	var after []func()
	switch {
	case (g.Status == Running || g.Status == Stopped) && p.closes(g):
		text = said + "No new step waits, so every step of the goal is done. Tell the user goal " + g.ID + " is done, with a short summary.\n"
		after = p.finishGoal(g, task)
	case said != "":
		text = said + p.next(g, writeNext)
	}
	if said != "" {
		text += Untrusted(report)
	}
	if !h.failed {
		delete(p.holds, id)
	}
	p.gmu.Unlock()
	run(after)
	return text, true
}

// finishGoal makes g done and returns what follows, to run without the lock.
// task is its last approved task, "" when unknown.
func (p *Planner) finishGoal(g Goal, task string) []func() {
	g.Status = Done
	if err := p.Store.Save(g); err != nil {
		p.note(g.ID, err.Error())
		return nil
	}
	p.note(g.ID, i18n.Sprintf("goal %s is done: all %d steps are approved", g.ID, len(g.Steps)))
	after := p.over(g)
	if p.Closed != nil {
		if task == "" {
			task = g.Steps[len(g.Steps)-1].TaskID
		}
		after = append(after, func() { p.Closed(g.ID, task) })
	}
	return after
}

// Restore closes the goals the last run left waiting for a step's answer:
// the request went with it. Call it only while no other moons runs on the
// project, whose goals may still wait. The orchestrator gets no turn, so opening moons
// calls no model.
func (p *Planner) Restore() error {
	goals, err := p.Store.List()
	var after []func()
	p.gmu.Lock()
	for _, g := range goals {
		if g.Orchestrator != p.Moon {
			continue
		}
		// As it is now: a merge may have closed it since the list.
		g, gerr := p.goalFor(g.ID)
		switch {
		case gerr != nil:
		case g.Status == Running && p.holds[g.ID] == nil && p.closes(g):
			after = append(after, p.finishGoal(g, "")...)
		case g.Parent != nil && g.Parent.Workspace && (g.Status == Running || g.Status == Proposed):
			after = append(after, p.stopRestarted(g)...)
		}
	}
	p.gmu.Unlock()
	run(after)
	if err != nil {
		return fmt.Errorf("goals: %w", err)
	}
	return nil
}
