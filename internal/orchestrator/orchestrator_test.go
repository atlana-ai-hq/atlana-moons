package orchestrator

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/plan"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// project is a repository with one commit, and its engine.
func project(t *testing.T) *Engine {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	root := t.TempDir()
	git(t, root, "init", "-q", "-b", "main")
	write(t, filepath.Join(root, "a.txt"), "a")
	git(t, root, "add", ".")
	git(t, root, "commit", "-qm", "first")
	run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, name, args...).Output()
	}
	return &Engine{Root: root, Trees: &worktree.Manager{Root: root, LookPath: exec.LookPath, Run: run}}
}

func show(jobs []Job) []string {
	var out []string
	for _, j := range jobs {
		out = append(out, strings.TrimSpace(j.ID+" "+string(j.Status)+" "+j.Worker))
	}
	return out
}

func expect(t *testing.T, what string, jobs []Job, want ...string) {
	t.Helper()
	if got := show(jobs); !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func TestDistributeAndDone(t *testing.T) {
	ctx, e := context.Background(), project(t)
	p := &plan.Plan{Streams: []plan.Stream{{ID: "a"}, {ID: "b", Deps: []string{"a"}}, {ID: "c"}, {ID: "d"}, {ID: "e", Unsure: "the drawing"}, {ID: "f", Done: true}, {ID: "g", Deps: []string{"f"}}}}
	dist := func(dry bool, workers ...string) []Job {
		t.Helper()
		jobs, _, err := e.Distribute(ctx, p, workers, dry)
		if err != nil {
			t.Fatal(err)
		}
		return jobs
	}
	expect(t, "no workers", dist(false), "a queued", "b waiting", "c queued", "d queued", "e blocked", "f done", "g queued")
	expect(t, "dry run", dist(true, "w1"), "a assigned w1", "b waiting", "c queued", "d queued", "e blocked", "f done", "g queued")
	if l := e.Trees.List(); len(l) != 0 {
		t.Fatalf("a dry run made %v", l)
	}
	// Two independent streams go to two workers; the rest stays in the queue.
	first := []string{"a assigned w1", "b waiting", "c assigned w2", "d queued", "e blocked", "f done", "g queued"}
	expect(t, "two workers", dist(false, "w1", "w2"), first...)
	expect(t, "again", dist(false, "w1", "w2"), first...)
	// Ticked in the plan, but the work isn't merged: b still waits.
	p.Streams[0].Done = true
	expect(t, "ticked early", dist(false, "w1", "w2"), first...)
	p.Streams[0].Done = false

	refused := func(code string) {
		t.Helper()
		var we *worktree.Error
		if _, err := e.Done(ctx, "w1"); !errors.As(err, &we) || we.Code != code {
			t.Fatalf("done: %v, want %s", err, code)
		}
	}
	refused(worktree.CodeNotMerged) // no commits
	tree := e.Trees.List()[0].Path
	write(t, filepath.Join(tree, "new.txt"), "work of a")
	git(t, tree, "add", ".")
	git(t, tree, "commit", "-qm", "a")
	refused(worktree.CodeNotMerged) // not merged
	git(t, e.Root, "merge", "-q", "--no-ff", "-m", "merge", worktree.Branch("a"))
	write(t, filepath.Join(tree, "more.txt"), "x")
	refused(worktree.CodeRemoveFailed) // uncommitted work
	if err := os.Remove(filepath.Join(tree, "more.txt")); err != nil {
		t.Fatal(err)
	}
	if a, err := e.Done(ctx, "w1"); err != nil || a.StreamID != "a" {
		t.Fatalf("%v %v", a, err)
	}
	refused(worktree.CodeMissing)
	expect(t, "after a", dist(false, "w1", "w2"), "a done", "b assigned w1", "c assigned w2", "d queued", "e blocked", "f done", "g queued")
	for _, w := range e.Trees.List() {
		if _, err := os.Stat(filepath.Join(w.Path, "new.txt")); (err == nil) != (w.StreamID == "b") {
			t.Errorf("stream %s has a's work: %v", w.StreamID, err == nil)
		}
	}
	// Work outside the plan still shows, also without a plan.
	if _, err := e.Trees.Add(ctx, "w3", "extra"); err != nil {
		t.Fatal(err)
	}
	jobs, err := e.Jobs(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 || jobs[2].ID != "extra" {
		t.Errorf("without a plan: %q", show(jobs))
	}
}

func TestFailuresAreReported(t *testing.T) {
	ctx, e := context.Background(), project(t)
	p := &plan.Plan{Streams: []plan.Stream{{ID: "a"}, {ID: "b"}}}
	git(t, e.Root, "worktree", "add", "-q", "-b", worktree.Branch("b"), filepath.Join(t.TempDir(), "x"))
	jobs, given, err := e.Distribute(ctx, p, []string{"w1", "w2"}, false)
	var we *worktree.Error
	if !errors.As(err, &we) || we.Code != worktree.CodeConflict || len(given) != 1 {
		t.Fatalf("%v %v", given, err)
	}
	expect(t, "one failed", jobs, "a assigned w1", "b queued")
	write(t, filepath.Join(e.Root, ".moons", "state", "roles", "queue.json"), "{")
	if _, err := e.Jobs(p); err == nil {
		t.Error("a broken queue was ignored")
	}
	if _, err := e.Done(ctx, "w1"); err == nil || len(e.Trees.List()) != 1 {
		t.Errorf("done with a broken queue: %v", err)
	}
}
