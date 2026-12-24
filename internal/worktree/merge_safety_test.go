package worktree

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Ecosystem US-2: approvals that arrive together merge one at a time, each
// from its own Manager, and every merge lands.
func TestConcurrentMerges(t *testing.T) {
	root := repo(t)
	ctx := context.Background()
	var ids []string
	for i := range 6 {
		id := fmt.Sprintf("t_%012x", 0xc0+i)
		a, err := manager(root).AddTask(ctx, "moon-dev", id)
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(a.Path, id+".txt"), id+"\n")
		commitIn(t, manager(root), a, "task "+id)
		ids = append(ids, id)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(ids))
	for i, id := range ids {
		wg.Go(func() {
			_, errs[i] = manager(root).MergeTask(ctx, id, "Merge task "+id, "")
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("%s: %v", ids[i], err)
		}
	}
	if n := git(t, root, "rev-list", "--count", "--merges", "HEAD"); n != fmt.Sprint(len(ids)) {
		t.Errorf("%s merges, want %d", n, len(ids))
	}
	if st := git(t, root, "status", "--porcelain", "--untracked-files=no"); st != "" {
		t.Errorf("left behind: %q", st)
	}
}

// A merge that stops while someone else's merge is in progress leaves that
// merge alone: aborting it would throw away another process's work.
func TestAbortLeavesOtherMerges(t *testing.T) {
	root := repo(t)
	m := manager(root)
	ctx := context.Background()
	git(t, root, "checkout", "-qb", "other")
	write(t, filepath.Join(root, "a.txt"), "other\n")
	git(t, root, "commit", "-qam", "other")
	git(t, root, "checkout", "-q", "-")
	write(t, filepath.Join(root, "a.txt"), "mine\n")
	git(t, root, "commit", "-qam", "mine")
	if out, err := m.git(ctx, root, "merge", "other"); err == nil {
		t.Fatalf("no conflict: %s", out)
	}
	theirs := git(t, root, "rev-parse", "MERGE_HEAD")
	err := m.abortMerge(ctx, "main", strings.Repeat("0", 40), errors.New("index.lock exists"))
	var we *Error
	if !errors.As(err, &we) || we.Code != CodeMergeFailed || !strings.Contains(err.Error(), "another merge") {
		t.Errorf("%v", err)
	}
	if git(t, root, "rev-parse", "MERGE_HEAD") != theirs {
		t.Error("the other merge was aborted")
	}
	// Its own merge it still aborts.
	if err := m.abortMerge(ctx, "main", theirs, errors.New("conflict")); err == nil || git(t, root, "status", "--porcelain") != "" {
		t.Errorf("own merge not aborted: %v", err)
	}
}

// A merge that landed before moons stopped is recorded, and work left in the
// task's folder since then is kept, not deleted.
func TestRecoveredMergeKeepsUnsavedWork(t *testing.T) {
	root := repo(t)
	m := manager(root)
	ctx := context.Background()
	id := "t_0000000000d1"
	a, err := m.AddTask(ctx, "moon-dev", id)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(a.Path, "x.txt"), "x\n")
	commitIn(t, m, a, "work")
	tip, err := m.TaskTip(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	git(t, root, "merge", "-q", "--no-ff", "-m", "Merge task "+id+" (moon-dev): x", tip)
	write(t, filepath.Join(a.Path, "late.txt"), "unsaved\n")
	res, err := m.MergeTask(ctx, id, "Merge task "+id, tip)
	if err != nil || res.Commit != git(t, root, "rev-parse", "HEAD") || !strings.Contains(res.Note, "late.txt") {
		t.Fatalf("%+v %v", res, err)
	}
	if git(t, a.Path, "status", "--porcelain") != "?? late.txt" {
		t.Error("the folder changed")
	}
	if err := m.DiscardTask(ctx, id); err != nil { // /discard still may
		t.Error(err)
	}
}

// A branch git won't delete doesn't keep an unchanged task waiting for ever.
func TestUnchangedTaskClosesWhenItsBranchStays(t *testing.T) {
	root := repo(t)
	m := manager(root)
	ctx := context.Background()
	id := "t_0000000000d2"
	a, err := m.AddTask(ctx, "moon-dev", id)
	if err != nil {
		t.Fatal(err)
	}
	git(t, a.Path, "checkout", "-q", "--detach")
	git(t, root, "checkout", "-q", TaskBranch(id)) // the user looks at it: it can't be deleted
	res, err := m.MergeTask(ctx, id, "Merge task "+id, a.Base)
	if err != nil || res.Commit != "" || !strings.Contains(res.Note, "still there") {
		t.Fatalf("%+v %v", res, err)
	}
}
