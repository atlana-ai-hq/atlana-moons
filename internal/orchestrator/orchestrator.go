// Package orchestrator hands the plan's streams to free workers in dependency
// order (US-27). The order is decided here, not by a model.
//
// What each stream's state is comes from the plan and the worktrees; only the
// streams finished with Done are stored, in .moons/state/roles/queue.json.
package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/plan"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

// Status of a job.
type Status string

const (
	Assigned Status = "assigned"
	Queued   Status = "queued"  // ready, waiting for a worker
	Waiting  Status = "waiting" // for other streams
	Blocked  Status = "blocked" // a dependency can't be read
	Done     Status = "done"
)

// Job is one stream and where it stands.
type Job struct {
	ID        string   `json:"id"`
	Title     string   `json:"title,omitempty"`
	Ref       string   `json:"plan_ref,omitempty"` // "" for a stream that isn't in the plan
	DependsOn []string `json:"depends_on"`
	Status    Status   `json:"status"`
	WaitsFor  []string `json:"waits_for,omitempty"`
	Reason    string   `json:"reason,omitempty"` // why it is blocked
	Worker    string   `json:"worker,omitempty"`
	Worktree  string   `json:"worktree_id,omitempty"`
	Branch    string   `json:"branch,omitempty"`
	Path      string   `json:"path,omitempty"`
	Report    *Report  `json:"report,omitempty"` // the last check, of an assigned job (US-29)
}

// Engine works on the project at Root.
type Engine struct {
	Root  string
	Trees *worktree.Manager
	Now   func() time.Time // nil uses time.Now
}

const queueFile = "roles/queue.json"

type queue struct {
	V    int       `json:"v"`
	Jobs []doneJob `json:"jobs"`
}

type doneJob struct {
	ID        string    `json:"id"`
	Status    Status    `json:"status"`
	Worker    string    `json:"worker"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (e *Engine) state() string { return filepath.Join(e.Root, ".moons", "state") }

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}

func (e *Engine) load() (queue, error) {
	q := queue{V: 1}
	root, err := os.OpenRoot(e.state())
	if errors.Is(err, os.ErrNotExist) {
		return q, nil
	}
	if err != nil {
		return q, err
	}
	defer root.Close()
	b, err := root.ReadFile(queueFile)
	if errors.Is(err, os.ErrNotExist) {
		return q, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &q)
	}
	if err != nil {
		return q, errors.New(i18n.Sprintf("can't read .moons/state/%s: %v", queueFile, err))
	}
	return q, nil
}

// Jobs returns every stream of p, in plan order, then the assigned streams
// that aren't in it. p may be nil.
func (e *Engine) Jobs(p *plan.Plan) ([]Job, error) {
	q, err := e.load()
	if err != nil {
		return nil, err
	}
	done := map[string]bool{}
	for _, j := range q.Jobs {
		done[j.ID] = done[j.ID] || j.Status == Done
	}
	trees := map[string]worktree.Assignment{}
	for _, t := range e.Trees.List() {
		trees[t.StreamID] = t
	}
	var out []Job
	assign := func(j *Job, t worktree.Assignment) {
		j.Report = e.LastReport(t.StreamID)
		j.Status, j.Worker, j.Worktree, j.Branch, j.Path = Assigned, t.Moon, t.ID, t.Branch, t.Path
	}
	if p != nil {
		for _, s := range p.Streams {
			done[s.ID] = done[s.ID] || s.Done
		}
		// Someone is still at work on an assigned stream, even a ticked one:
		// its work may not be merged.
		for id := range trees {
			delete(done, id)
		}
		for _, s := range p.Streams {
			j := Job{ID: s.ID, Title: s.Title, Ref: s.Ref, DependsOn: append([]string{}, s.Deps...), Status: Queued}
			wait := p.Waiting(s, done)
			if t, ok := trees[s.ID]; ok {
				assign(&j, t)
				delete(trees, s.ID)
			} else if done[s.ID] {
				j.Status = Done
			} else if s.Unsure != "" {
				j.Status, j.Reason = Blocked, s.Unsure
			} else if len(wait) > 0 {
				j.Status, j.WaitsFor = Waiting, wait
			}
			out = append(out, j)
		}
	}
	for _, t := range e.Trees.List() {
		if _, ok := trees[t.StreamID]; ok {
			j := Job{ID: t.StreamID, DependsOn: []string{}}
			assign(&j, t)
			out = append(out, j)
		}
	}
	return out, nil
}

// Distribute gives each queued stream to a free worker, in order, and returns
// all the jobs as they end up. With dry set, it only says who would get what.
// On an error, the jobs assigned so far stay assigned.
func (e *Engine) Distribute(ctx context.Context, p *plan.Plan, workers []string, dry bool) (jobs []Job, given []Job, err error) {
	jobs, err = e.Jobs(p)
	if err != nil {
		return nil, nil, err
	}
	free := slices.Clone(workers)
	for _, j := range jobs {
		free = slices.DeleteFunc(free, func(w string) bool { return w == j.Worker })
	}
	for i := range jobs {
		if len(free) == 0 || jobs[i].Status != Queued {
			continue
		}
		j := &jobs[i]
		if dry {
			j.Branch = worktree.Branch(j.ID)
		} else {
			t, err := e.Trees.Add(ctx, free[0], j.ID)
			if err != nil {
				return jobs, given, err
			}
			j.Worktree, j.Branch, j.Path = t.ID, t.Branch, t.Path
		}
		j.Status, j.Worker = Assigned, free[0]
		free = free[1:]
		given = append(given, *j)
	}
	return jobs, given, nil
}

// Done finishes worker's stream once its work is merged, so the streams that
// depend on it can start from that work.
func (e *Engine) Done(ctx context.Context, worker string) (worktree.Assignment, error) {
	q, err := e.load() // before the worktree goes
	if err != nil {
		return worktree.Assignment{}, err
	}
	t, err := e.Trees.Finish(ctx, worker)
	if err != nil {
		return t, err
	}
	q.V = 1
	q.Jobs = slices.DeleteFunc(q.Jobs, func(j doneJob) bool { return j.ID == t.StreamID })
	q.Jobs = append(q.Jobs, doneJob{ID: t.StreamID, Status: Done, Worker: worker, UpdatedAt: e.now()})
	b, err := json.MarshalIndent(q, "", "  ")
	if err == nil {
		err = store.ReplaceFile(e.state(), queueFile, append(b, '\n'))
	}
	if err != nil {
		return t, errors.New(i18n.Sprintf("the worktree is gone, but stream %s couldn't be recorded as done (%v); tick its tasks in the plan", t.StreamID, err))
	}
	return t, nil
}
