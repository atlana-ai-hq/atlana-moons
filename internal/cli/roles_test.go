package cli

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner}
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/w1/moon.yaml":    moonFile("w1", "sonnet") + "role: worker\n",
		"moons/w2/moon.yaml":    moonFile("w2", "sonnet") + "role: worker\n",
		"moons/eye/moon.yaml":   moonFile("eye", "sonnet") + "role: watcher\n",
		"moons/plain/moon.yaml": moonFile("plain", "sonnet"),
	})
	expect := func(want int, text string, args ...string) string {
		t.Helper()
		code, out, errOut := run(env, args...)
		if code != want || !strings.Contains(out+errOut, text) {
			t.Fatalf("%v: exit %d, want %d with %q\n%s%s", args, code, want, text, out, errOut)
		}
		return out
	}
	expect(ExitOK, "no worker has a worktree", "roles", "status")
	expect(ExitError, "worktree_create_failed", "roles", "assign", "w1", "--stream", "s1") // not a repository
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", env.Cwd}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	expect(ExitOK, "moons/stream-s1", "roles", "assign", "w1", "--stream", "s1")
	expect(ExitOK, "moons/stream-s2", "roles", "assign", "--stream", "s2", "w2")
	expect(ExitInvalid, "worktree_conflict", "roles", "assign", "w1", "--stream", "s3")
	expect(ExitInvalid, "only a worker", "roles", "assign", "eye", "--stream", "s3")
	expect(ExitInvalid, "only a worker", "roles", "assign", "plain", "--stream", "s3")
	expect(ExitInvalid, "no moon named", "roles", "assign", "nobody", "--stream", "s3")
	for _, args := range [][]string{{"roles"}, {"roles", "what"}, {"roles", "assign", "w1"}, {"roles", "release"}, {"roles", "status", "x"}} {
		expect(ExitInvalid, "usage: moons roles", args...)
	}
	var st struct{ Jobs []map[string]any }
	if err := json.Unmarshal([]byte(expect(ExitOK, "", "roles", "status", "--json")), &st); err != nil || len(st.Jobs) != 2 || st.Jobs[0]["worker"] != "w1" || st.Jobs[0]["error"] != nil {
		t.Fatalf("%v %v", err, st)
	}
	path := func(i int) string { return st.Jobs[i]["path"].(string) }
	expect(ExitOK, "WORKTREE", "roles", "status")
	put(t, path(0), map[string]string{"new.txt": "x"})
	expect(ExitError, "uncommitted work", "roles", "release", "w1")
	if err := os.Remove(filepath.Join(path(0), "new.txt")); err != nil {
		t.Fatal(err)
	}
	expect(ExitOK, "moons/stream-s1", "roles", "release", "w1")
	if err := os.RemoveAll(path(1)); err != nil {
		t.Fatal(err)
	}
	expect(ExitOK, "worktree_missing", "roles", "status")
	expect(ExitOK, "moons/stream-s2", "roles", "release", "w2")
	expect(ExitOK, "no worker has a worktree", "roles", "status")
}

func TestRolesDistribute(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner}
	git := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", args, out)
		}
	}
	expect := func(want int, text string, args ...string) {
		t.Helper()
		code, out, errOut := run(env, args...)
		if code != want || !strings.Contains(out+errOut, text) {
			t.Fatalf("%v: exit %d, want %d with %q\n%s%s", args, code, want, text, out, errOut)
		}
	}
	root := filepath.Join(env.Cwd, ".moons")
	put(t, root, map[string]string{
		"moons/w1/moon.yaml":   moonFile("w1", "sonnet") + "role: worker\n",
		"moons/free/moon.yaml": moonFile("free", "sonnet"),
		"moons/eye/moon.yaml":  moonFile("eye", "sonnet") + "role: watcher\n",
	})
	expect(ExitInvalid, "needs a valid moon with `role: orchestrator`", "roles", "distribute")
	put(t, root, map[string]string{"moons/orch/moon.yaml": moonFile("orch", "sonnet") + "role: orchestrator\n"})
	expect(ExitError, "no plan found", "roles", "distribute")
	put(t, env.Cwd, map[string]string{".plan/plan.yml": "version: 1\n"})
	expect(ExitError, "plan_unreadable", "roles", "distribute")
	expect(ExitError, "plan_unreadable", "roles", "status")
	put(t, env.Cwd, map[string]string{
		".plan/plan.yml":                                   "version: 2\n",
		".plan/stories/US-1/README.md":                     "# US-1: S\n\n**Depends on:** None\n",
		".plan/stories/US-1/streams/1/README.md":           "# US-1 · Stream 1: First\n\n**Depends on:** None\n",
		".plan/stories/US-1/streams/1/milestones/1/1.1.md": "- [ ] t\n",
		".plan/stories/US-1/streams/2/README.md":           "# US-1 · Stream 2: Second\n\n**Depends on:** Stream 1\n",
		".plan/stories/US-1/streams/3/README.md":           "# US-1 · Stream 3: Third\n\n**Depends on:** None\n",
		".plan/stories/US-1/streams/4/README.md":           "# US-1 · Stream 4: Fourth\n\n**Depends on:** the drawing\n",
	})
	git(env.Cwd, "init", "-q")
	git(env.Cwd, "add", ".")
	git(env.Cwd, "commit", "-qm", "x")
	expect(ExitOK, "w1 would get stream us-1-s1: First", "roles", "distribute", "--dry-run")
	expect(ExitOK, "us-1-s1  queued", "roles", "status")
	// US-47: streams start as tasks in the running app; with none, the
	// command says so after the dry run.
	expect(ExitError, "type /distribute", "roles", "distribute")
	expect(ExitOK, "", "roles", "assign", "w1", "--stream", "us-1-s1")
	expect(ExitOK, "nothing was assigned", "roles", "distribute", "--dry-run")
	expect(ExitOK, "stream us-1-s3 is ready and waits for a free worker", "roles", "status")
	expect(ExitOK, "stream us-1-s2 waits for us-1-s1", "roles", "status")
	expect(ExitOK, "can't read its dependency: \"the drawing\"", "roles", "status")
	expect(ExitOK, `"orchestrator": "orch"`, "roles", "status", "--json")
	expect(ExitError, "no commits yet", "roles", "done", "w1")
	tree := (&App{Env: env}).worktrees().List()[0].Path
	put(t, tree, map[string]string{"new.txt": "x"})
	git(tree, "add", ".")
	git(tree, "commit", "-qm", "work")
	expect(ExitError, "isn't merged", "roles", "done", "w1")
	git(env.Cwd, "merge", "-q", "moons/stream-us-1-s1")
	expect(ExitOK, "us-1-s1 is done; w1 is free", "roles", "done", "w1")
	expect(ExitOK, "w1 would get stream us-1-s2: Second", "roles", "distribute", "--dry-run")
	expect(ExitOK, "1 stream(s) done", "roles", "status")
	for _, args := range [][]string{{"roles", "done"}, {"roles", "distribute", "x"}} {
		expect(ExitInvalid, "usage: moons roles", args...)
	}
	if b := (&App{Env: env}).brief(slog.New(slog.DiscardHandler), "us-1-s1"); !strings.Contains(b, "- [ ] t") {
		t.Errorf("brief %q", b)
	}
}

// US-51: roles integrate is removed and says what to do instead.
func TestRolesIntegrateRemoved(t *testing.T) {
	var out, errb bytes.Buffer
	a := &App{Stdout: &out, Stderr: &errb, Env: Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner}}
	if code := a.Run([]string{"roles", "integrate", "dev"}); code != ExitInvalid {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(errb.String(), "`roles integrate` was removed") || !strings.Contains(errb.String(), "moons tasks approve") || out.Len() != 0 {
		t.Errorf("stderr %q stdout %q", errb.String(), out.String())
	}
}
