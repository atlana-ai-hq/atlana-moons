package worktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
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

// repo makes a repository with one commit, away from the user's git config.
func repo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	write(t, filepath.Join(dir, "a.txt"), "one\n")
	write(t, filepath.Join(dir, "sub", "b.txt"), "two\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-qm", "first")
	return dir
}

func manager(root string) *Manager {
	return &Manager{Root: root, LookPath: exec.LookPath, Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, name, args...).Output()
	}}
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("error %v, want %s", err, code)
	}
}

func TestTwoWorkers(t *testing.T) {
	ctx, root := context.Background(), repo(t)
	m := manager(root)
	if _, ok, err := m.Active(ctx, "w1"); ok || err != nil {
		t.Fatalf("active before assign: %v %v", ok, err)
	}
	for _, w := range []string{"w1", "w2"} {
		if _, err := m.Add(ctx, w, "s-"+w); err != nil {
			t.Fatal(err)
		}
	}
	a1, ok1, err1 := m.Active(ctx, "w1")
	a2, ok2, err2 := m.Active(ctx, "w2")
	if !ok1 || !ok2 || err1 != nil || err2 != nil || a1.Dir == a2.Dir || a1.Branch != "moons/stream-s-w1" {
		t.Fatalf("%+v %v %v / %+v %v %v", a1, ok1, err1, a2, ok2, err2)
	}
	write(t, filepath.Join(a1.Dir, "a.txt"), "from w1\n")
	write(t, filepath.Join(a2.Dir, "a.txt"), "from w2\n")
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "one\n" {
		t.Errorf("main checkout changed: %q", b)
	}
	// The worktrees' files stay out of the main checkout's status.
	if st := git(t, root, "status", "--porcelain", "-uall"); strings.Contains(st, "state/worktrees") {
		t.Errorf("status shows the worktrees:\n%s", st)
	}

	_, err := m.Add(ctx, "w1", "other")
	wantCode(t, err, CodeConflict)
	_, err = m.Add(ctx, "w3", "s-w2")
	wantCode(t, err, CodeConflict)

	// Work that isn't committed, or isn't on a branch, is never removed.
	_, err = m.Remove(ctx, "w1")
	wantCode(t, err, CodeRemoveFailed)
	git(t, a1.Dir, "commit", "-qam", "w1 work")
	git(t, a1.Dir, "checkout", "-q", "--detach")
	_, err = m.Remove(ctx, "w1")
	wantCode(t, err, CodeRemoveFailed)
	git(t, a1.Dir, "checkout", "-q", a1.Branch)
	if _, err := m.Remove(ctx, "w1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a1.Path); !os.IsNotExist(err) {
		t.Errorf("worktree still there: %v", err)
	}
	if _, ok, err := m.Active(ctx, "w1"); ok || err != nil {
		t.Errorf("active after release: %v %v", ok, err)
	}
	_, err = m.Remove(ctx, "w1")
	wantCode(t, err, CodeMissing)
	// The branch kept the work, and assigning the stream again continues it.
	again, err := m.Add(ctx, "w3", "s-w1")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(again.Dir, "a.txt")); string(b) != "from w1\n" {
		t.Errorf("stream restarted: %q", b)
	}
}

func TestProjectBelowTheRepository(t *testing.T) {
	ctx, root := context.Background(), repo(t)
	a, err := manager(filepath.Join(root, "sub")).Add(ctx, "w", "s")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a.Dir, "b.txt")); err != nil {
		t.Errorf("wrong folder: %v", err)
	}
	// A folder that was never committed isn't in the worktree: undo it all.
	write(t, filepath.Join(root, "new", "c.txt"), "x")
	_, err = manager(filepath.Join(root, "new")).Add(ctx, "w", "s2")
	wantCode(t, err, CodeCreateFailed)
	if out := git(t, root, "branch", "--list", "moons/stream-s2"); out != "" {
		t.Errorf("branch left behind: %s", out)
	}
	if out := git(t, root, "worktree", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("worktree left behind:\n%s", out)
	}
}

func TestErrors(t *testing.T) {
	ctx, root := context.Background(), repo(t)
	m := manager(root)
	for _, s := range []string{"", "-x", "a/b", "..", "A", "a b"} {
		_, err := m.Add(ctx, "w", s)
		wantCode(t, err, CodeCreateFailed)
	}
	none := manager(root)
	none.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	_, err := none.Add(ctx, "w", "s")
	wantCode(t, err, CodeGitMissing)
	_, err = manager(t.TempDir()).Add(ctx, "w", "s") // not a repository
	wantCode(t, err, CodeCreateFailed)
	git(t, root, "worktree", "add", "-q", "-b", Branch("taken"), filepath.Join(t.TempDir(), "x"))
	_, err = m.Add(ctx, "w", "taken")
	wantCode(t, err, CodeConflict)
	if l := m.List(); len(l) != 0 {
		t.Errorf("records left: %+v", l)
	}

	// Someone deleted the folder: no worktree, and release cleans up.
	a, err := m.Add(ctx, "w", "s")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(a.Path); err != nil {
		t.Fatal(err)
	}
	_, ok, err := m.Active(ctx, "w")
	wantCode(t, err, CodeMissing)
	if ok {
		t.Error("a missing worktree is active")
	}
	if _, err := m.Remove(ctx, "w"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Add(ctx, "w", "s"); err != nil {
		t.Errorf("assign again: %v", err)
	}
}

// A cloned repository can hold a record, but not a worktree git knows.
func TestPlantedRecord(t *testing.T) {
	ctx, root := context.Background(), repo(t)
	m, victim := manager(root), t.TempDir()
	rec := filepath.Join(root, ".moons", "state", "roles", "worktrees", "wt_000000000000.json")
	write(t, rec, `{"v":1,"id":"wt_000000000000","moon":"w","stream_id":"s","path":"`+filepath.ToSlash(victim)+`","branch":"main","status":"active"}`)
	write(t, filepath.Join(root, ".moons", "state", "worktrees", "wt_000000000000", "x"), "x")
	_, ok, err := m.Active(ctx, "w")
	wantCode(t, err, CodeMissing)
	if ok {
		t.Error("planted record accepted")
	}
	_, err = m.Remove(ctx, "w")
	wantCode(t, err, CodeRemoveFailed)
	if l := m.List(); len(l) != 1 || l[0].Path == victim || l[0].Branch != "moons/stream-s" {
		t.Errorf("record trusted: %+v", l)
	}
}
