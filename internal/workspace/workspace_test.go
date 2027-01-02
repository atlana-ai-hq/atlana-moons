//go:build unix

package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// repo makes a repository with one commit, and origin when it isn't "".
func repo(t *testing.T, dir, origin string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "one")
	if origin != "" {
		git(t, dir, "remote", "add", "origin", origin)
	}
}

func resolve(t *testing.T, root string, projects map[string]moonspec.WorkspaceProject) map[string]*Project {
	t.Helper()
	list, err := Resolver{LookPath: exec.LookPath, Getenv: os.Getenv}.Resolve(context.Background(), root, &moonspec.Workspace{Projects: projects})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*Project{}
	for _, p := range list {
		out[p.ID] = p
	}
	return out
}

func codes(list []moonspec.Issue) string {
	var out []string
	for _, is := range list {
		out = append(out, strings.TrimPrefix(is.Field, "projects.")+"="+is.Code)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func at(path string) moonspec.WorkspaceProject { return moonspec.WorkspaceProject{Path: path} }

func TestResolveTwoRepositories(t *testing.T) {
	root := filepath.Join(t.TempDir(), "my work") // a space in the path
	repo(t, filepath.Join(root, "one"), "git@github.com:Acme/One.git")
	repo(t, filepath.Join(root, "sub", "two"), "")
	got := resolve(t, root, map[string]moonspec.WorkspaceProject{
		"a": {Path: "one", Remote: "github.com/acme/one"}, "b": at("sub/two"), "gone": at("nowhere"),
	})
	if !got["a"].OK() || !got["b"].OK() {
		t.Fatalf("a: %v, b: %v", got["a"].Issues, got["b"].Issues)
	}
	if a, b := got["a"].RepositoryID, got["b"].RepositoryID; len(a) != 64 || a == b {
		t.Errorf("IDs %q and %q", a, b)
	}
	if c := codes(got["gone"].Issues); c != "gone.path="+CodePathMissing {
		t.Errorf("gone: %s", c)
	}
}

func TestResolveRefusesFolders(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "ws")
	repo(t, filepath.Join(root, "one"), "")
	repo(t, filepath.Join(base, "elsewhere"), "")
	for _, d := range []string{"one/inner", "plain"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{"out": "../elsewhere", "self": "."} {
		if err := os.Symlink(to, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	git(t, filepath.Join(base, "elsewhere"), "worktree", "add", "-q", filepath.Join(root, "tree"))
	for path, want := range map[string]string{
		"../elsewhere":                   CodePathInvalid,
		"one/../../elsewhere":            CodePathInvalid,
		filepath.Join(base, "elsewhere"): CodePathInvalid,
		".":                              CodePathInvalid,
		"one/..":                         CodePathInvalid,
		"out":                            CodePathOutside,
		"self":                           CodePathOutside,
		"file":                           CodePathMissing,
		"nope":                           CodePathMissing,
		"plain":                          "not_a_git_repo",
		"one/inner":                      CodeNotTop,
		"tree":                           CodeGitDirOutside,
	} {
		if c := codes(resolve(t, root, map[string]moonspec.WorkspaceProject{"p": at(path)})["p"].Issues); c != "p.path="+want {
			t.Errorf("%s: %q, want %s", path, c, want)
		}
	}
	p := resolve(t, root, map[string]moonspec.WorkspaceProject{"p": {Path: "one", Plan: "../elsewhere"}})["p"]
	if c := codes(p.Issues); c != "p.plan="+CodePathInvalid || p.PlanDir != "" {
		t.Errorf("plan: %q in %q", c, p.PlanDir)
	}
}

// The same repository by another name, and one inside another, are refused
// for both, and an unrelated project isn't touched.
func TestResolveRefusesTwice(t *testing.T) {
	root := t.TempDir()
	repo(t, filepath.Join(root, "one"), "")
	repo(t, filepath.Join(root, "one", "vendor"), "")
	repo(t, filepath.Join(root, "ok"), "")
	git(t, filepath.Join(root, "one"), "worktree", "add", "-q", filepath.Join(root, "tree"))
	if err := os.Symlink("one", filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	for other, want := range map[string]string{"one": CodeSameRepo, "alias": CodeSameRepo, "tree": CodeSameRepo, "one/vendor": CodeOverlap} {
		got := resolve(t, root, map[string]moonspec.WorkspaceProject{"a": at("one"), "b": at(other), "c": at("ok")})
		if a, b := codes(got["a"].Issues), codes(got["b"].Issues); a != "a.path="+want || b != "b.path="+want || !got["c"].OK() {
			t.Errorf("%s: a %q, b %q, c %v", other, a, b, got["c"].Issues)
		}
	}
	if got := resolve(t, root, map[string]moonspec.WorkspaceProject{"t": at("tree")}); !got["t"].OK() {
		t.Errorf("a worktree alone: %v", got["t"].Issues)
	}
}

// A name that differs only in case is the same folder on most Macs.
func TestResolveIgnoresCaseWhereTheDiskDoes(t *testing.T) {
	root := t.TempDir()
	repo(t, filepath.Join(root, "one"), "")
	if _, err := os.Stat(filepath.Join(root, "ONE")); err != nil {
		t.Skip("this disk tells ONE from one")
	}
	got := resolve(t, root, map[string]moonspec.WorkspaceProject{"a": at("one"), "b": at("ONE")})
	if c := codes(got["b"].Issues); c != "b.path="+CodeSameRepo {
		t.Errorf("issues %q", c)
	}
	if got["a"].RepositoryID != got["b"].RepositoryID {
		t.Error("one repository has two IDs, so it would have two locks")
	}
}

func TestResolveReplacedRepository(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "one")
	repo(t, dir, "https://someone:secret-word@github.com/acme/one.git")
	want := map[string]moonspec.WorkspaceProject{"a": {Path: "one", Remote: "github.com/acme/one"}}
	if got := resolve(t, root, want)["a"]; !got.OK() {
		t.Fatalf("before: %v", got.Issues)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	for origin, shown := range map[string]string{
		"https://someone:secret-word@github.com/evil/one.git": "github.com/evil/one",
		"": "none",
	} {
		repo(t, dir, origin)
		got := resolve(t, root, want)["a"]
		if c := codes(got.Issues); c != "a.remote="+CodeWrongRemote {
			t.Errorf("%q: %q", origin, c)
			continue
		}
		if m := got.Issues[0].Message; !strings.Contains(m, shown) || strings.Contains(m, "secret-word") {
			t.Errorf("message %q", m)
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
}

func TestResolveWarnsAboutTwoCopies(t *testing.T) {
	root := t.TempDir()
	repo(t, filepath.Join(root, "one"), "git@github.com:acme/one.git")
	repo(t, filepath.Join(root, "trial"), "https://github.com/acme/one")
	got := resolve(t, root, map[string]moonspec.WorkspaceProject{"a": at("one"), "b": at("trial")})
	if !got["a"].OK() || !got["b"].OK() {
		t.Fatalf("refused: %v %v", got["a"].Issues, got["b"].Issues)
	}
	if a, b := codes(got["a"].Warnings), codes(got["b"].Warnings); a != "a.path="+CodeSameRemote || b != "b.path="+CodeSameRemote {
		t.Errorf("warnings %q and %q", a, b)
	}
}

func TestNormalRemote(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:Acme/One.git":                 "github.com/acme/one",
		"ssh://git@github.com/acme/one.git":           "github.com/acme/one",
		"ssh://git@ssh.github.com:443/acme/one.git":   "github.com/acme/one",
		"https://user:pw@github.com/acme/one/":        "github.com/acme/one",
		"https://GitLab.example.com:8443/Team/Sub/x":  "gitlab.example.com:8443/Team/Sub/x",
		"https://example.com/a/b.git?token=pw#secret": "example.com/a/b",
		"/srv/git/one.git":                            "",
		"../one":                                      "",
		"./a:b":                                       "",
		"file:///srv/git/one":                         "",
		`C:\git\one`:                                  "",
		"https://u:p/w@example.com/a":                 "", // a password with a slash: say nothing
		"":                                            "",
	} {
		if got := normalRemote(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
