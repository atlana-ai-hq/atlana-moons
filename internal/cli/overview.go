package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/workflow"
)

// Bounds of an overview (docs/adr/0010-mission-overview-protocol.md).
const (
	overviewFinished = 20  // the newest finished goals and runs, each
	overviewAlerts   = 20  // the newest alerts
	overviewText     = 200 // runes of a request, title, question, note or summary
)

// overviewReader reads the project's records for Mission Control. It writes
// nothing and calls no model. A record whose file didn't change isn't read
// again.
type overviewReader struct {
	a     *App
	roles *appRoles

	mu    sync.Mutex
	goals map[string]cachedRecord[mission.Goal]
	runs  map[string]cachedRecord[mission.Run]
}

type cachedRecord[T any] struct {
	mod  time.Time
	size int64
	v    T
}

func (r *overviewReader) read() mission.Overview {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.a.tasksDir().Dir
	var o mission.Overview
	o.Goals, r.goals = section(filepath.Join(state, "goals"), "goal.json", r.goals, r.goal, func(g mission.Goal) bool { return g.Status == string(goal.Done) })
	o.Runs, r.runs = section(filepath.Join(state, "workflows"), "run.json", r.runs, r.run, func(w mission.Run) bool { return workflow.Run{Status: workflow.Status(w.Status)}.Ended() })
	o.Budget, o.Pauses, o.Alerts = r.budget(), r.pauses(), r.alerts()
	o.At = time.Now()
	return o
}

// section reads one record per folder of dir: every open one, and the newest
// finished ones, oldest first. cache is what the last reading knew.
func section[T any](dir, file string, cache map[string]cachedRecord[T], load func(id string) (T, error), finished func(T) bool) (mission.Section[T], map[string]cachedRecord[T]) {
	next := map[string]cachedRecord[T]{}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return mission.Section[T]{Read: true}, next
	}
	s := mission.Section[T]{Read: err == nil}
	var bad []string
	if err != nil {
		bad = append(bad, err.Error())
	}
	var ids []string
	for _, e := range entries {
		id := e.Name()
		info, err := os.Stat(filepath.Join(dir, id, file))
		if errors.Is(err, fs.ErrNotExist) {
			continue // not a record, or one being made or removed
		}
		c, ok := cachedRecord[T]{}, false
		if err == nil {
			c, ok = cache[id]
			ok = ok && c.mod.Equal(info.ModTime()) && c.size == info.Size()
		}
		if err == nil && !ok {
			c = cachedRecord[T]{mod: info.ModTime(), size: info.Size()}
			c.v, err = load(id)
		}
		if err != nil {
			bad = append(bad, i18n.Sprintf("can't read %s: %v", id, err))
			continue
		}
		next[id] = c
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := next[ids[i]], next[ids[j]]
		if !a.mod.Equal(b.mod) {
			return a.mod.After(b.mod)
		}
		return ids[i] < ids[j]
	})
	n := 0
	for _, id := range ids { // newest first
		if finished(next[id].v) {
			if n++; n > overviewFinished {
				s.More++
				continue
			}
		}
		s.Items = append(s.Items, next[id].v)
	}
	slices.Reverse(s.Items)
	if len(bad) > 0 {
		s.Read, s.Err = false, strings.Join(bad[:min(len(bad), 3)], "\n")
	}
	return s, next
}

func (r *overviewReader) goal(id string) (mission.Goal, error) {
	g, err := r.a.goalsDir().Get(id)
	if err != nil {
		return mission.Goal{}, err
	}
	out := mission.Goal{ID: g.ID, Orchestrator: g.Orchestrator, Request: short(g.Request), Status: string(g.Status), StopReason: g.StopReason, Budget: g.Budget, Steps: []mission.Step{}}
	for _, n := range g.Spent {
		out.Spent += n
	}
	if g.Parent != nil {
		out.Parent, out.ParentStep = g.Parent.Goal, g.Parent.Step
	}
	for _, s := range g.Steps {
		out.Steps = append(out.Steps, mission.Step{N: s.N, Title: short(s.Title), Moon: s.Template, Status: string(s.Status), Task: s.TaskID, Goal: s.GoalID, Failures: s.Failures})
	}
	return out, nil
}

func (r *overviewReader) run(id string) (mission.Run, error) {
	st := r.a.workflowStore()
	w, err := st.Get(id)
	if err != nil {
		return mission.Run{}, err
	}
	out := mission.Run{ID: w.ID, Workflow: w.Workflow, Chat: w.Chat, Status: string(w.Status), Steps: []mission.RunStep{}}
	for _, s := range w.Steps {
		rs := mission.RunStep{ID: s.ID, Status: string(s.Status), Task: s.TaskID, Code: s.Code, Note: short(s.Note)}
		if s.Status == workflow.StepWaiting && s.Approval != "" {
			rs.Approval = s.Approval
			if def, err := st.Spec(id); err == nil {
				for _, d := range def.Steps {
					if d.ID == s.ID {
						rs.Question = short(d.Gate)
					}
				}
			}
		}
		out.Steps = append(out.Steps, rs)
	}
	return out, nil
}

func (r *overviewReader) budget() mission.Section[mission.Budget] {
	if r.a.ledger == nil {
		return mission.Section[mission.Budget]{}
	}
	st := r.a.ledger.Status()
	if st.Unreadable != "" {
		return mission.Section[mission.Budget]{Err: st.Unreadable}
	}
	return mission.Section[mission.Budget]{Read: true, Items: []mission.Budget{{Tokens: st.Tokens, Estimated: st.Estimated, Calls: st.Calls,
		MaxTokens: st.Caps.MaxTokens, MaxCalls: st.Caps.MaxCalls, Stopped: st.Open, Reason: short(st.Reason)}}}
}

func (r *overviewReader) pauses() mission.Section[mission.Pause] {
	s := mission.Section[mission.Pause]{Read: true}
	for name, st := range r.roles.stores {
		if p, ok := st.Paused(name); ok {
			s.Items = append(s.Items, mission.Pause{Moon: name, By: p.By, Reason: short(p.Reason)})
		}
	}
	slices.SortFunc(s.Items, func(a, b mission.Pause) int { return strings.Compare(a.Moon, b.Moon) })
	return s
}

func (r *overviewReader) alerts() mission.Section[mission.Alert] {
	l, err := r.roles.Alerts(overviewAlerts)
	if err != nil {
		return mission.Section[mission.Alert]{Err: err.Error()}
	}
	s := mission.Section[mission.Alert]{Read: true}
	for _, a := range l {
		s.Items = append(s.Items, mission.Alert{ID: a.ID, At: a.TS, Rule: a.Rule, Severity: string(a.Severity), Moon: a.Moon, Task: a.Task, Summary: short(a.Summary), Action: a.Action})
	}
	return s
}

// short is s in at most overviewText runes.
func short(s string) string { return clipRunes(s, overviewText) }

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
