package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func commit(t *testing.T, dir, file, text string) {
	t.Helper()
	write(t, filepath.Join(dir, file), text)
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-qm", "change "+file)
}

func TestMergeAndLand(t *testing.T) {
	ctx, root := context.Background(), repo(t)
	m := manager(root)
	add := func(moon, stream string) Assignment {
		t.Helper()
		a, err := m.Add(ctx, moon, stream)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	has := func(a Assignment, file string) bool { _, err := os.Stat(filepath.Join(a.Dir, file)); return err == nil }
	w1, w2 := add("w1", "s1"), add("w2", "s2")
	_, err := m.Merge(ctx, "w1")
	wantCode(t, err, CodeNotMerged) // nothing yet
	commit(t, w1.Dir, "one.txt", "1")
	write(t, filepath.Join(w1.Dir, "loose.txt"), "x")
	_, err = m.Merge(ctx, "w1")
	wantCode(t, err, CodeNotMerged) // uncommitted
	_ = os.Remove(filepath.Join(w1.Dir, "loose.txt"))
	commit(t, w1.Dir, "a.txt", "from w1\n")
	commit(t, w2.Dir, "a.txt", "from w2\n")

	mg, err := m.Merge(ctx, "w1")
	if err != nil {
		t.Fatal(err)
	}
	if d, err := m.Diff(ctx, mg); err != nil || !strings.Contains(d, "one.txt") || strings.Contains(d, "from w2") {
		t.Errorf("diff %q %v", d, err)
	}
	if m.integration(ctx) != "" {
		t.Error("Merge made the branch")
	}
	// New work during the check: the checked merge may not land.
	commit(t, w1.Dir, "late.txt", "x")
	wantCode(t, m.Land(ctx, mg), CodeIntegrateFailed)
	if mg, err = m.Merge(ctx, "w1"); err != nil {
		t.Fatal(err)
	}
	head := git(t, root, "rev-parse", "HEAD")
	if err := m.Land(ctx, mg); err != nil {
		t.Fatal(err)
	}
	if git(t, root, "rev-parse", "HEAD") != head || git(t, root, "status", "--porcelain", "-uno") != "" {
		t.Error("the main checkout changed")
	}
	if _, err := m.Finish(ctx, "w1"); err != nil {
		t.Fatal(err)
	}
	_, err = m.Merge(ctx, "w2")
	wantCode(t, err, CodeIntegrateFailed) // both changed a.txt
	if !strings.Contains(err.Error(), "a.txt") {
		t.Errorf("conflict doesn't name the file: %v", err)
	}
	// The next worktree has the merged work, and what was merged by hand.
	commit(t, root, "hand.txt", "x")
	w3 := add("w3", "s3")
	if !has(w3, "one.txt") || !has(w3, "hand.txt") {
		t.Error("a new worktree misses finished work")
	}
	commit(t, w3.Dir, "three.txt", "3")
	if mg, err = m.Merge(ctx, "w3"); err != nil {
		t.Fatal(err)
	}
	if d, _ := m.Diff(ctx, mg); strings.Contains(d, "hand.txt") || !strings.Contains(d, "three.txt") {
		t.Errorf("diff %q", d)
	}
	// A folder with the branch checked out would fall out of step.
	other := filepath.Join(t.TempDir(), "x")
	git(t, root, "worktree", "add", "-q", other, Integration)
	wantCode(t, m.Land(ctx, mg), CodeConflict)
	git(t, root, "worktree", "remove", other)
	if err := m.Land(ctx, mg); err != nil {
		t.Fatal(err)
	}
	wantCode(t, m.Land(ctx, mg), CodeIntegrateFailed) // the branch moved
	_, err = m.Merge(ctx, "w3")
	wantCode(t, err, CodeConflict) // already merged
	// Once the user merges the branch, work starts from their branch again.
	git(t, root, "merge", "-q", Integration)
	if s, err := m.start(ctx); err != nil || s != git(t, root, "rev-parse", "HEAD") {
		t.Errorf("start %s %v", s, err)
	}
}

func TestCurrentBranchConflicts(t *testing.T) {
	ctx, root := context.Background(), repo(t)
	m := manager(root)
	a, err := m.Add(ctx, "w1", "s1")
	if err != nil {
		t.Fatal(err)
	}
	commit(t, a.Dir, "a.txt", "theirs\n")
	mg, err := m.Merge(ctx, "w1")
	if err == nil {
		err = m.Land(ctx, mg)
	}
	if err != nil {
		t.Fatal(err)
	}
	commit(t, root, "a.txt", "mine\n")
	_, err = m.Add(ctx, "w2", "s2")
	wantCode(t, err, CodeIntegrateFailed)
	if len(m.List()) != 1 {
		t.Error("a failed add left a record")
	}
}
