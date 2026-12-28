package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	taskA = "t_aaaaaaaaaaaa"
	taskB = "t_bbbbbbbbbbbb"
)

// US-38: two tasks of one moon get separate trees and branches from HEAD.
func TestTwoTasksOfOneMoon(t *testing.T) {
	ctx, root := context.Background(), repo(t)
	head := git(t, root, "rev-parse", "HEAD")
	m := manager(root)
	a, err := m.AddTask(ctx, "moon-dev", taskA)
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.AddTask(ctx, "moon-dev", taskB)
	if err != nil {
		t.Fatal(err)
	}
	if a.Path == b.Path || a.Branch != "moons/task-"+taskA || b.Branch != "moons/task-"+taskB {
		t.Fatalf("%+v %+v", a, b)
	}
	for _, x := range []Assignment{a, b} {
		if x.Base != head || x.Kind != KindTask || x.Dir != x.Path {
			t.Errorf("%+v", x)
		}
		if got := git(t, x.Path, "rev-parse", "HEAD"); got != head {
			t.Errorf("%s starts at %s, want %s", x.Branch, got, head)
		}
	}
	// What one task changes, the other doesn't see.
	write(t, filepath.Join(a.Dir, "a.txt"), "changed by A\n")
	if b, _ := os.ReadFile(filepath.Join(b.Dir, "a.txt")); string(b) != "one\n" {
		t.Errorf("task B sees task A's change: %q", b)
	}
	// Tasks are not stream assignments.
	if l := m.List(); len(l) != 0 {
		t.Errorf("tasks listed as streams: %+v", l)
	}
	if _, ok, _ := m.Active(ctx, "moon-dev"); ok {
		t.Error("a task counts as the moon's stream worktree")
	}
	if l := m.Tasks(); len(l) != 2 {
		t.Fatalf("tasks %+v", l)
	}
	got, ok, err := m.TaskTree(ctx, taskA)
	if !ok || err != nil || got.Path != a.Path || got.Dir != a.Dir {
		t.Fatalf("TaskTree: %v %v %+v", ok, err, got)
	}
	// The worktrees' files stay out of the main checkout's status.
	if st := git(t, root, "status", "--porcelain", "--untracked-files=all"); strings.Contains(st, ".moons/state/worktrees/wt_") {
		t.Errorf("worktree files in the main checkout's status: %q", st)
	}
}

func TestTaskInSubfolderProject(t *testing.T) {
	ctx, root := context.Background(), repo(t)
	m := manager(filepath.Join(root, "sub"))
	a, err := m.AddTask(ctx, "moon-dev", taskA)
	if err != nil {
		t.Fatal(err)
	}
	if a.Dir != filepath.Join(a.Path, "sub") {
		t.Fatalf("Dir %s", a.Dir)
	}
	if _, err := os.Stat(filepath.Join(a.Dir, "b.txt")); err != nil {
		t.Error(err)
	}
}

func TestRemoveTaskKeepsBranch(t *testing.T) {
	ctx, root := context.Background(), repo(t)
	m := manager(root)
	a, err := m.AddTask(ctx, "moon-dev", taskA)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(a.Dir, "new.txt"), "x\n")
	_, err = m.RemoveTask(ctx, taskA)
	wantCode(t, err, CodeRemoveFailed) // uncommitted work
	git(t, a.Dir, "add", ".")
	git(t, a.Dir, "commit", "-qm", "work")
	if _, err := m.RemoveTask(ctx, taskA); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.Path); !os.IsNotExist(err) {
		t.Error("worktree still there")
	}
	git(t, root, "rev-parse", "--verify", "moons/task-"+taskA)
	if _, ok, _ := m.TaskTree(ctx, taskA); ok {
		t.Error("removed task still has a tree")
	}
	_, err = m.RemoveTask(ctx, taskA)
	wantCode(t, err, CodeMissing)
}

func TestAddTaskRefusals(t *testing.T) {
	ctx, root := context.Background(), repo(t)
	m := manager(root)
	_, err := m.AddTask(ctx, "moon-dev", "../x")
	wantCode(t, err, CodeCreateFailed)
	if _, err := m.AddTask(ctx, "moon-dev", taskA); err != nil {
		t.Fatal(err)
	}
	_, err = m.AddTask(ctx, "moon-dev", taskA)
	wantCode(t, err, CodeConflict)

	plain := t.TempDir() // not a repository
	_, err = manager(plain).AddTask(ctx, "moon-dev", taskB)
	wantCode(t, err, CodeNotAGitRepo)

	empty := t.TempDir() // a repository without a commit
	git(t, empty, "init", "-q")
	_, err = manager(empty).AddTask(ctx, "moon-dev", taskB)
	wantCode(t, err, CodeCreateFailed)

	old := manager(root)
	old.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if len(args) == 3 && args[2] == "version" {
			return []byte("git version 2.37.9\n"), nil
		}
		return exec.CommandContext(ctx, name, args...).Output()
	}
	_, err = old.AddTask(ctx, "moon-dev", taskB)
	wantCode(t, err, CodeGitTooOld)
}

func TestGitAtLeast(t *testing.T) {
	for v, want := range map[string]bool{
		"git version 2.38.0":                 true,
		"git version 2.39.5 (Apple Git-154)": true,
		"git version 3.0.0":                  true,
		"git version 2.37.9":                 false,
		"git version 1.99.0":                 false,
		"git version 2.windows":              false,
		"nonsense":                           false,
		"git version 2.45.1.windows.1":       true,
	} {
		if got := gitAtLeast(v, MinGit); got != want {
			t.Errorf("%q: %v", v, got)
		}
	}
}

// Names come as they are, not quoted and in codes.
func TestNewFilesKeepsNames(t *testing.T) {
	root := repo(t)
	m := manager(root)
	a, err := m.AddTask(context.Background(), "moon-dev", taskA)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a file.txt", "relatório.md"}
	for _, f := range want {
		write(t, filepath.Join(a.Path, f), "x\n")
	}
	commitIn(t, m, a, "task a")
	write(t, filepath.Join(a.Path, want[1]), "y\n")
	commitIn(t, m, a, "again")
	got, err := m.NewFiles(context.Background(), TaskBranch(taskA), "")
	slices.Sort(got)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("files %q, %v", got, err)
	}
}
