package worktree

import (
	"context"
	"path/filepath"
	"testing"
)

// US-51: roles integrate is gone, but a stream an older moons merged on
// moons/integrate can still be finished; one merged nowhere can't. A new
// worktree starts from the checked-out branch alone.
func TestFinishAfterIntegrateRemoved(t *testing.T) {
	ctx, root := context.Background(), repo(t)
	m := manager(root)
	a, err := m.Add(ctx, "w1", "s1")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(a.Dir, "new.txt"), "w1\n")
	git(t, a.Path, "add", ".")
	git(t, a.Path, "commit", "-qm", "w1 work")
	_, err = m.Finish(ctx, "w1")
	wantCode(t, err, CodeNotMerged)

	git(t, root, "branch", Integration, a.Branch) // as an older moons left it
	if _, err := m.Finish(ctx, "w1"); err != nil {
		t.Fatalf("finish with work on %s: %v", Integration, err)
	}

	b, err := m.Add(ctx, "w2", "s2")
	if err != nil {
		t.Fatal(err)
	}
	if b.Base != git(t, root, "rev-parse", "HEAD") {
		t.Errorf("base %s isn't HEAD", b.Base)
	}
}
