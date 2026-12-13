package orchestrator

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/plan"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
)

// streamPlan is a plan with two independent streams and one that waits for
// the first.
func streamPlan(t *testing.T) *plan.Plan {
	t.Helper()
	dir := t.TempDir()
	file := func(name, text string) { write(t, filepath.Join(dir, name), text) }
	file("plan.yml", "version: 2\n")
	file("stories/US-1/README.md", "# US-1: S\n\n**Depends on:** None\n")
	file("stories/US-1/streams/1/README.md", "# US-1 · Stream 1: A\n\n**Depends on:** None\n")
	file("stories/US-1/streams/1/milestones/1/1.1.md", "- [ ] write A-TASK\n")
	file("stories/US-1/streams/2/README.md", "# US-1 · Stream 2: B\n\n**Depends on:** Stream 1\n")
	file("stories/US-1/streams/3/README.md", "# US-1 · Stream 3: C\n\n**Depends on:** None\n")
	p, err := plan.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// fakeTasks is a task list that Start adds to.
type fakeTasks struct {
	tasks   []task.Task
	prompts map[string]string
	fail    error
}

func (f *fakeTasks) start(_ context.Context, worker, stream, prompt string) (string, error) {
	if f.fail != nil {
		return "", f.fail
	}
	tk, err := task.New(worker, prompt, StreamParent(stream), time.Now())
	if err != nil {
		return "", err
	}
	f.tasks = append(f.tasks, tk)
	f.prompts[stream] = prompt
	return tk.ID, nil
}

func (f *fakeTasks) set(stream string, s task.Status) {
	for i := range f.tasks {
		if f.tasks[i].Parent.ID == stream {
			f.tasks[i].Status = s
		}
	}
}

func TestDistributeStartsTasks(t *testing.T) {
	ctx, e, p := context.Background(), project(t), streamPlan(t)
	f := &fakeTasks{prompts: map[string]string{}}
	e.Tasks = func() []task.Task { return f.tasks }
	e.Start = f.start
	s1, s2, s3 := p.Streams[0].ID, p.Streams[1].ID, p.Streams[2].ID

	// Dry run: who would get what, and nothing starts.
	_, given, err := e.Distribute(ctx, p, []string{"w1", "w2"}, true)
	if err != nil || len(given) != 2 || len(f.tasks) != 0 || given[0].Task != "" {
		t.Fatalf("dry: %+v %v %d", given, err, len(f.tasks))
	}
	// One worker: only the first ready stream starts, with its brief.
	jobs, given, err := e.Distribute(ctx, p, []string{"w1"}, false)
	if err != nil || len(given) != 1 || given[0].ID != s1 || given[0].Task == "" || given[0].Branch != task.Branch(given[0].Task) {
		t.Fatalf("given %+v %v", given, err)
	}
	if !strings.Contains(f.prompts[s1], "A-TASK") || !strings.Contains(f.prompts[s1], "stream "+s1) {
		t.Errorf("prompt %q", f.prompts[s1])
	}
	expect(t, "started", jobs, s1+" assigned w1", s2+" waiting", s3+" queued")
	// Again: w1 is busy and s1 isn't started twice.
	if _, given, _ = e.Distribute(ctx, p, []string{"w1"}, false); len(given) != 0 || len(f.tasks) != 1 {
		t.Fatalf("twice: %+v", given)
	}
	// A rejected task keeps working on its stream; a failed one frees it.
	f.set(s1, task.Failed)
	jobs, _ = e.Jobs(p)
	expect(t, "failed", jobs, s1+" queued", s2+" waiting", s3+" queued")
	f.tasks = nil
	// Approved: done, and the stream that waited for it is ready.
	if _, _, err = e.Distribute(ctx, p, []string{"w1", "w2"}, false); err != nil || len(f.tasks) != 2 {
		t.Fatalf("%v %d", err, len(f.tasks))
	}
	f.set(s1, task.Approved)
	jobs, _ = e.Jobs(p)
	expect(t, "approved", jobs, s1+" done", s2+" queued", s3+" assigned w2")
	// Pruned: the queue remembers it.
	if err := e.Finished(s1, "w1"); err != nil {
		t.Fatal(err)
	}
	f.tasks = f.tasks[1:]
	jobs, _ = e.Jobs(p)
	expect(t, "pruned", jobs, s1+" done", s2+" queued", s3+" assigned w2")
	// US-49: at tasks.max_running, the rest wait without an error.
	f.tasks, f.fail = nil, &task.Error{Code: task.CodeTooManyTasks, Message: "2 tasks are working"}
	jobs, given, err = e.Distribute(ctx, p, []string{"w1"}, false)
	if err != nil || len(given) != 0 || jobs[1].Status != Queued || jobs[1].Reason != task.CodeTooManyTasks || jobs[2].Reason != task.CodeTooManyTasks {
		t.Fatalf("capped: %+v %+v %v", given, jobs, err)
	}
	// A start that fails stops there.
	f.fail = errors.New("boom")
	if _, _, err = e.Distribute(ctx, p, []string{"w1"}, false); err == nil {
		t.Error("no error")
	}
}

func TestStreamTasksIgnoreOtherParents(t *testing.T) {
	e, p := project(t), streamPlan(t)
	tk, _ := task.New("w1", "x", task.FromChat("c"), time.Now())
	g, _ := task.New("w1", "x", task.Parent{Kind: "goal", ID: p.Streams[0].ID}, time.Now())
	g.Status = task.Approved
	e.Tasks = func() []task.Task { return []task.Task{tk, g} }
	jobs, _ := e.Jobs(p)
	expect(t, "others", jobs, p.Streams[0].ID+" queued", p.Streams[1].ID+" waiting", p.Streams[2].ID+" queued")
}
