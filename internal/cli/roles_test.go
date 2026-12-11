package cli

import (
	"encoding/json"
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
	var rows []map[string]string
	if err := json.Unmarshal([]byte(expect(ExitOK, "", "roles", "status", "--json")), &rows); err != nil || len(rows) != 2 || rows[0]["moon"] != "w1" || rows[0]["error"] != "" {
		t.Fatalf("%v %v", err, rows)
	}
	expect(ExitOK, "WORKTREE", "roles", "status")
	put(t, rows[0]["path"], map[string]string{"new.txt": "x"})
	expect(ExitError, "uncommitted work", "roles", "release", "w1")
	if err := os.Remove(filepath.Join(rows[0]["path"], "new.txt")); err != nil {
		t.Fatal(err)
	}
	expect(ExitOK, "moons/stream-s1", "roles", "release", "w1")
	if err := os.RemoveAll(rows[1]["path"]); err != nil {
		t.Fatal(err)
	}
	expect(ExitOK, "worktree_missing", "roles", "status")
	expect(ExitOK, "moons/stream-s2", "roles", "release", "w2")
	expect(ExitOK, "no worker has a worktree", "roles", "status")
}
