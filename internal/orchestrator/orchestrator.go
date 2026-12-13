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
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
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
	Task      string   `json:"task_id,omitempty"` // the stream's task (US-47)
	Report    *Report  `json:"report,omitempty"`  // the last check, of an assigned job (US-29)
}

// Engine works on the project at Root.
type Engine struct {
	Root  string
	Trees *worktree.Manager
	Now   func() time.Time // nil uses time.Now
	// Tasks lists the project's tasks; a task whose parent is a stream of
	// the plan (kind "plan") works on it, or finished it once approved
	// (US-47). nil: no tasks.
	Tasks func() []task.Task
	// Start starts a task of worker for stream with prompt and returns its
	// id. With Start set, Distribute starts tasks instead of adding
	// worktrees (US-47).
	Start func(ctx context.Context, worker, stream, prompt string) (string, error)
}

// StreamParent is the parent of the task that works on stream (US-47).
func StreamParent(stream string) task.Parent { return task.Parent{Kind: "plan", ID: stream} }

// streamTasks returns the live task of each stream, and the streams whose
// task was approved.
func (e *Engine) streamTasks() (live map[string]task.Task, approved map[string]bool) {
	live, approved = map[string]task.Task{}, map[string]bool{}
	if e.Tasks == nil {
		return
	}
	for _, t := range e.Tasks() {
		switch {
		case t.Parent.Kind != "plan" || t.Parent.ID == "":
		case t.Status == task.Approved:
			approved[t.Parent.ID] = true
		case !t.Ended():
			live[t.Parent.ID] = t
		}
	}
	return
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
	live, approved := e.streamTasks()
	for id := range approved {
		done[id] = true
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
		for id := range live {
			delete(done, id)
		}
		for _, s := range p.Streams {
			j := Job{ID: s.ID, Title: s.Title, Ref: s.Ref, DependsOn: append([]string{}, s.Deps...), Status: Queued}
			wait := p.Waiting(s, done)
			if t, ok := trees[s.ID]; ok {
				assign(&j, t)
				delete(trees, s.ID)
			} else if t, ok := live[s.ID]; ok {
				j.Status, j.Worker, j.Branch, j.Task = Assigned, t.Moon, t.Branch, t.ID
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
// On an error, the jobs assigned so far stay assigned. With e.Start set, a
// stream starts as a task of its worker, with the plan's brief as its prompt
// (US-47); a worker runs one stream at a time.
func (e *Engine) Distribute(ctx context.Context, p *plan.Plan, workers []string, dry bool) (jobs []Job, given []Job, err error) {
	jobs, err = e.Jobs(p)
	if err != nil {
		return nil, nil, err
	}
	free := slices.Clone(workers)
	for _, j := range jobs {
		free = slices.DeleteFunc(free, func(w string) bool { return w == j.Worker })
	}
	capped := false
	for i := range jobs {
		if jobs[i].Status == Queued && capped {
			jobs[i].Reason = task.CodeTooManyTasks
		}
		if len(free) == 0 || capped || jobs[i].Status != Queued {
			continue
		}
		j := &jobs[i]
		switch {
		case dry && e.Start != nil:
		case dry:
			j.Branch = worktree.Branch(j.ID)
		case e.Start != nil:
			s, _ := p.Stream(j.ID)
			brief, err := p.Brief(s)
			if err != nil {
				return jobs, given, err
			}
			id, err := e.Start(ctx, free[0], j.ID, StreamPrompt(j.ID, j.Title, brief))
			if task.IsCode(err, task.CodeTooManyTasks) {
				// tasks.max_running (US-49): the rest wait, not an error.
				capped, j.Reason = true, task.CodeTooManyTasks
				continue
			}
			if err != nil {
				return jobs, given, err
			}
			j.Task, j.Branch = id, task.Branch(id)
		default:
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

// StreamPrompt is the first message of a stream's task (US-47).
func StreamPrompt(id, title, brief string) string {
	return "Work on stream " + id + " (" + title + ") of the project's plan. " +
		"Its part of the plan is below: do its tasks in order, with their tests, " +
		"commit nothing outside this worktree, and end with a short report of what " +
		"you did and what is left.\n\n" + brief
}

// Finished records stream as done by worker, after its task was approved
// (US-47), so it stays done once the task's folder is pruned.
func (e *Engine) Finished(stream, worker string) error {
	q, err := e.load()
	if err != nil {
		return err
	}
	return e.saveDone(q, stream, worker)
}

func (e *Engine) saveDone(q queue, stream, worker string) error {
	q.V = 1
	q.Jobs = slices.DeleteFunc(q.Jobs, func(j doneJob) bool { return j.ID == stream })
	q.Jobs = append(q.Jobs, doneJob{ID: stream, Status: Done, Worker: worker, UpdatedAt: e.now()})
	b, err := json.MarshalIndent(q, "", "  ")
	if err != nil {
		return err
	}
	return store.ReplaceFile(e.state(), queueFile, append(b, '\n'))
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
	if err := e.saveDone(q, t.StreamID, worker); err != nil {
		return t, errors.New(i18n.Sprintf("the worktree is gone, but stream %s couldn't be recorded as done (%v); tick its tasks in the plan", t.StreamID, err))
	}
	return t, nil
}
