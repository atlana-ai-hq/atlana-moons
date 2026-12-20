//go:build unix

package gitinspect

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type repo struct {
	t    *testing.T
	dir  string
	home string
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &repo{t: t, dir: dir, home: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + r.home}
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) put(name, text string) {
	r.t.Helper()
	p := filepath.Join(r.dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) commit(msg string) string {
	r.git("add", "-A")
	r.git("commit", "-q", "--allow-empty", "-m", msg)
	return r.git("rev-parse", "HEAD")
}

func (r *repo) openAt(dir string) (*Inspector, error) {
	return Open(context.Background(), dir, exec.LookPath, func(k string) string {
		if k == "HOME" {
			return r.home
		}
		if k == "PATH" {
			return os.Getenv(k)
		}
		return ""
	})
}

func (r *repo) open() *Inspector {
	r.t.Helper()
	in, err := r.openAt(r.dir)
	if err != nil {
		r.t.Fatal(err)
	}
	return in
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("%v, want %s", err, code)
	}
}

func TestState(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	s, err := r.open().State(ctx)
	if err != nil || s.Head != "" || s.Branch != "main" || s.Dirty() {
		t.Fatalf("empty repository: %+v %v", s, err)
	}
	r.put("a.txt", "one\n")
	r.put("gone.txt", "x\n")
	r.put("with space\n.txt", "x\n")
	head := r.commit("first")
	s, _ = r.open().State(ctx)
	if s.Head != head || s.Dirty() || s.Ahead != nil {
		t.Fatalf("clean: %+v", s)
	}
	clean := s.Digest

	r.put("a.txt", "two\n")
	r.put("new.txt", "n\n")
	r.put("with space\n.txt", "y\n")
	r.put("dir/sub.txt", "u\n")
	if err := os.Remove(filepath.Join(r.dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	r.git("add", "new.txt")
	s, err = r.open().State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []File{
		{Path: "a.txt", Unstaged: "M"}, {Path: "gone.txt", Unstaged: "D"}, {Path: "new.txt", Staged: "A"},
		{Path: "with space\n.txt", Unstaged: "M"}, {Path: "dir/sub.txt", Untracked: true},
	}
	if !slices.Equal(s.Files, want) || s.Digest == clean {
		t.Errorf("files %+v", s.Files)
	}
	dirty := s.Digest
	r.put("dir/sub.txt", "longer\n")
	if s, _ = r.open().State(ctx); s.Digest == dirty {
		t.Error("an edit to an untracked file left the digest as it was")
	}

	r.commit("second")
	r.git("checkout", "-q", "--detach")
	if s, _ = r.open().State(ctx); s.Branch != "" || s.Head == "" {
		t.Errorf("detached: %+v", s)
	}
}

func TestConflictAndUpstream(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	r.put("a", "base\n")
	r.commit("base")
	r.git("branch", "up")
	r.git("checkout", "-q", "-b", "side")
	r.put("a", "side\n")
	r.commit("side")
	r.git("checkout", "-q", "main")
	r.git("branch", "-q", "--set-upstream-to=up")
	r.put("a", "main\n")
	r.commit("main")
	s, _ := r.open().State(ctx)
	if s.Upstream != "up" || s.Ahead == nil || *s.Ahead != 1 || *s.Behind != 0 {
		t.Errorf("upstream: %+v", s)
	}
	cmd := exec.Command("git", "-C", r.dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "merge", "side")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + r.home}
	if cmd.Run() == nil {
		t.Fatal("expected a conflict")
	}
	s, err := r.open().State(ctx)
	if err != nil || len(s.Files) != 1 || !s.Files[0].Conflicted {
		t.Fatalf("%+v %v", s, err)
	}
	ch, err := r.open().Changes(ctx, s.Head, "")
	if err != nil || len(ch) != 1 || ch[0].Path != "a" {
		t.Errorf("changes in a conflict: %+v %v", ch, err)
	}
}

func TestChanges(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	r.put("a.txt", "one\ntwo\n")
	r.put("old.txt", "same\n")
	r.put(":colon", "x\n")
	base := r.commit("base")
	r.put("a.txt", "one\n2\n3\n")
	r.put("bin", "\x00\x01\x02")
	r.put(":colon", "y\n")
	r.git("mv", "old.txt", "new.txt")
	if err := os.Symlink("/etc/passwd", filepath.Join(r.dir, "link")); err != nil {
		t.Fatal(err)
	}
	tip := r.commit("tip")
	in := r.open()
	got, err := in.Changes(ctx, base, tip)
	if err != nil {
		t.Fatal(err)
	}
	want := []Change{
		{Path: ":colon", Status: "M", Added: 1, Deleted: 1},
		{Path: "a.txt", Status: "M", Added: 2, Deleted: 1},
		{Path: "bin", Status: "A", Binary: true},
		{Path: "link", Status: "A", Added: 1, Kind: "symlink"},
		{Path: "new.txt", Status: "A", Added: 1},
		{Path: "old.txt", Status: "D", Deleted: 1},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
	p, cut, err := in.Patch(ctx, base, tip, "a.txt")
	if err != nil || cut || !strings.Contains(string(p), "\n+3\n") || strings.Contains(string(p), "colon") {
		t.Errorf("%v %v %s", cut, err, p)
	}
	if p, _, _ = in.Patch(ctx, base, tip, "bin"); !strings.Contains(string(p), "Binary files") {
		t.Errorf("%s", p)
	}
	if err := os.Chmod(filepath.Join(r.dir, "a.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if ch, err := in.Changes(ctx, tip, ""); err != nil || len(ch) != 1 || ch[0].Path != "a.txt" {
		t.Errorf("a new mode is a change: %+v %v", ch, err)
	}
	if same, err := in.Changes(ctx, tip, tip); err != nil || len(same) != 0 || same == nil {
		t.Errorf("no changes: %+v %v", same, err)
	}

	r.put("big.txt", strings.Repeat("a long enough line\n", 300_000))
	big := r.commit("big")
	if p, cut, err = in.Patch(ctx, tip, big, "big.txt"); err != nil || !cut || len(p) != maxPatch {
		t.Errorf("big patch: cut %v, %d bytes, %v", cut, len(p), err)
	}
}

func TestCommitNames(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	first := r.commit("first")
	head := r.commit("second")
	r.git("tag", "v1")
	in := r.open()
	for name, want := range map[string]string{"main": head, first: first} {
		if got, err := in.Commit(ctx, name); err != nil || got != want {
			t.Errorf("%s: %s %v", name, got, err)
		}
	}
	for _, name := range []string{"", "HEAD", "main~1", "main^", "v1", "--all", "-h", "main..v1", "@{-1}", "nope", head[:12],
		strings.Repeat("0", 40), "refs/heads/main", "main\n", ":/first", "main^{/first}"} {
		_, err := in.Commit(ctx, name)
		wantCode(t, err, CodeUnknownRef)
	}
	if a, b, err := in.Divergence(ctx, first, head); err != nil || a != 1 || b != 0 {
		t.Errorf("%d %d %v", a, b, err)
	}
	r.git("checkout", "-q", "--orphan", "other")
	other := r.commit("other")
	_, err := in.MergeBase(ctx, head, other)
	wantCode(t, err, CodeUnknownRef)
}

// Nothing the repository configures may run, and nothing may change.
func TestNothingRuns(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	mark := filepath.Join(t.TempDir(), "ran")
	evil := filepath.Join(t.TempDir(), "evil.sh")
	if err := os.WriteFile(evil, []byte("#!/bin/sh\necho \"$0 $*\" >> "+mark+"\ncat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.put(".gitattributes", "*.txt filter=evil diff=evil\n")
	r.put("a.txt", "one\n")
	base := r.commit("base")
	r.put("a.txt", "two\n")
	tip := r.commit("tip")
	r.put("a.txt", "three\n")
	for k, v := range map[string]string{
		"core.fsmonitor": evil, "core.pager": evil, "pager.diff": evil, "pager.status": evil,
		"filter.evil.clean": evil, "filter.evil.smudge": evil, "filter.evil.required": "true",
		"diff.external": evil, "diff.evil.textconv": evil, "diff.evil.command": evil,
		"credential.helper": evil, "core.sshCommand": evil,
	} {
		r.git("config", k, v)
	}
	for _, h := range []string{"post-index-change", "reference-transaction", "fsmonitor-watchman"} {
		if err := os.MkdirAll(filepath.Join(r.dir, ".git", "hooks"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(evil, filepath.Join(r.dir, ".git", "hooks", h)); err != nil {
			t.Fatal(err)
		}
	}
	// Same content with a new time: git would like to note that in the index.
	r.put(".gitattributes", "*.txt filter=evil diff=evil\n")
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(r.dir, ".gitattributes"), later, later); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(r.dir, ".git", "index")
	before, _ := os.ReadFile(index)
	_ = os.Remove(mark)

	in := r.open()
	if !slices.Equal(in.Filters, []string{"evil"}) {
		t.Errorf("filters %v", in.Filters)
	}
	s, err := in.State(ctx)
	if err != nil || len(s.Files) != 1 {
		t.Fatalf("%+v %v", s, err)
	}
	for _, to := range []string{tip, ""} {
		ch, err := in.Changes(ctx, base, to)
		if err != nil || len(ch) != 1 || ch[0].Path != "a.txt" {
			t.Fatalf("%+v %v", ch, err)
		}
		p, _, err := in.Patch(ctx, base, to, "a.txt")
		if err != nil || !strings.Contains(string(p), "-one") {
			t.Fatalf("%s %v", p, err)
		}
	}
	if _, err := in.Tracked(ctx); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(mark); err == nil {
		t.Errorf("the repository's programs ran:\n%s", b)
	}
	if after, _ := os.ReadFile(index); string(after) != string(before) {
		t.Error("the index changed")
	}
}

func TestOpenRefuses(t *testing.T) {
	r := newRepo(t)
	_, err := r.openAt(t.TempDir())
	wantCode(t, err, CodeNotAGitRepo)
	_, err = Open(context.Background(), r.dir, func(string) (string, error) { return "", exec.ErrNotFound }, os.Getenv)
	wantCode(t, err, CodeGitMissing)

	elsewhere := t.TempDir()
	r.git("config", "core.worktree", elsewhere)
	_, err = r.openAt(r.dir)
	wantCode(t, err, CodeNotAGitRepo)
}

// A project in a folder of its repository sees only that folder.
func TestSubfolder(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	r.put("app/in.txt", "1\n")
	r.put("out.txt", "1\n")
	base := r.commit("base")
	r.put("app/in.txt", "2\n")
	r.put("out.txt", "2\n")
	in, err := r.openAt(filepath.Join(r.dir, "app"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := in.State(ctx)
	if err != nil || len(s.Files) != 1 || s.Files[0].Path != "in.txt" {
		t.Errorf("%+v %v", s, err)
	}
	ch, err := in.Changes(ctx, base, "")
	if err != nil || len(ch) != 1 || ch[0].Path != "in.txt" {
		t.Fatalf("%+v %v", ch, err)
	}
	if p, _, err := in.Patch(ctx, base, "", "in.txt"); err != nil || !strings.Contains(string(p), "+2") {
		t.Errorf("%s %v", p, err)
	}
	if f, err := in.Tracked(ctx); err != nil || !slices.Equal(f, []string{"in.txt"}) {
		t.Errorf("%v %v", f, err)
	}
	if err := os.Symlink("../out.txt", filepath.Join(in.Dir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := in.ReadFile("link", 100); err == nil {
		t.Error("read through a link out of the folder")
	}
}

func TestPage(t *testing.T) {
	text := "one\ntwo\nthrée\n"
	got, off := "", 0
	for {
		p, next := Page(text, off, 5)
		got += p
		if next == 0 {
			break
		}
		off = next
	}
	if got != text {
		t.Errorf("%q", got)
	}
	if p, n := Page("ééé", 0, 3); p != "é" || n != 2 {
		t.Errorf("%q %d", p, n)
	}
}
