package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// commitIn commits every change in a's worktree.
func commitIn(t *testing.T, m *Manager, a Assignment, msg string) {
	t.Helper()
	if _, err := m.StageTask(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if _, err := m.CommitTask(context.Background(), a, msg); err != nil {
		t.Fatal(err)
	}
}

// US-50: two tasks change the same line. The overlap shows before either
// merges; the second's conflict names the first; a resolver worktree holds
// the conflict, and its commit is the merge of both.
func TestConflictHelp(t *testing.T) {
	root := repo(t)
	m := manager(root)
	ctx := context.Background()
	a, err := m.AddTask(ctx, "moon-dev", taskA)
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.AddTask(ctx, "moon-dev", taskB)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(a.Path, "a.txt"), "one from a\n")
	write(t, filepath.Join(a.Path, "only-a.txt"), "a\n")
	commitIn(t, m, a, "task a")
	write(t, filepath.Join(b.Path, "a.txt"), "one from b\n")
	write(t, filepath.Join(b.Path, "sub", "b.txt"), "two from b\n")
	commitIn(t, m, b, "task b")

	fa, _ := m.ChangedFiles(ctx, taskA)
	fb, _ := m.ChangedFiles(ctx, taskB)
	if !slices.Equal(fa, []string{"a.txt", "only-a.txt"}) || !slices.Equal(fb, []string{"a.txt", "sub/b.txt"}) {
		t.Fatalf("changed %v %v", fa, fb)
	}
	if _, err := m.ChangedFiles(ctx, "../x"); err == nil {
		t.Error("bad id accepted")
	}

	if _, err := m.MergeTask(ctx, taskA, "Merge task "+taskA+" (moon-dev): change a", ""); err != nil {
		t.Fatal(err)
	}
	git(t, root, "commit", "--allow-empty", "-qm", "by hand, later")
	_, err = m.MergeTask(ctx, taskB, "Merge task "+taskB+" (moon-dev): change b", "")
	var conflict *ConflictError
	if !errors.As(err, &conflict) || !slices.Equal(conflict.Files, []string{"a.txt"}) {
		t.Fatalf("merge b: %v", err)
	}
	by := m.LastTaskMerges(ctx, []string{"a.txt", "sub/b.txt", "missing.txt"})
	if len(by) != 1 || by["a.txt"] != taskA {
		t.Fatalf("last merges %v", by)
	}

	const taskC = "t_cccccccccccc"
	c, err := m.AddTask(ctx, "moon-dev", taskC)
	if err != nil {
		t.Fatal(err)
	}
	files, err := m.StartMerge(ctx, c, taskB)
	if err != nil || !slices.Equal(files, []string{"a.txt"}) {
		t.Fatalf("start merge %v %v", files, err)
	}
	got, _ := os.ReadFile(filepath.Join(c.Path, "a.txt"))
	if !strings.Contains(string(got), "<<<<<<<") || !strings.Contains(string(got), "one from a") || !strings.Contains(string(got), "one from b") {
		t.Fatalf("no markers:\n%s", got)
	}
	write(t, filepath.Join(c.Path, "a.txt"), "one from a and b\n")
	commitIn(t, m, c, "task c: resolved")
	if parents := strings.Fields(git(t, c.Path, "log", "-1", "--format=%P")); len(parents) != 2 {
		t.Fatalf("the resolver's commit isn't a merge: %v", parents)
	}
	if _, err := m.MergeTask(ctx, taskC, "Merge task "+taskC+" (moon-dev): resolve", ""); err != nil {
		t.Fatal(err)
	}
	git(t, root, "merge-base", "--is-ancestor", "moons/task-"+taskB, "HEAD")
	if s, _ := os.ReadFile(filepath.Join(root, "sub", "b.txt")); string(s) != "two from b\n" {
		t.Errorf("b's other change: %q", s)
	}

	// A merge with nothing in the way starts clean: no conflicts.
	const taskD, taskE = "t_dddddddddddd", "t_eeeeeeeeeeee"
	d, _ := m.AddTask(ctx, "moon-dev", taskD)
	write(t, filepath.Join(d.Path, "d.txt"), "d\n")
	commitIn(t, m, d, "task d")
	e, _ := m.AddTask(ctx, "moon-dev", taskE)
	if files, err := m.StartMerge(ctx, e, taskD); err != nil || len(files) != 0 {
		t.Errorf("clean start %v %v", files, err)
	}
	if _, err := m.StartMerge(ctx, e, "nope"); err == nil {
		t.Error("bad id accepted")
	}
}
