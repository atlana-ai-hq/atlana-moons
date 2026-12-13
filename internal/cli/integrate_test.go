//go:build unix

package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// checker is a claude driver that answers the spec check.
type checker struct {
	quiet
	reply string
	reqs  []provider.Request
}

func (c *checker) Stream(_ context.Context, r provider.Request) (<-chan provider.Event, error) {
	c.reqs = append(c.reqs, r)
	ch := make(chan provider.Event, 2)
	ch <- provider.Event{Kind: provider.EventTextDelta, Text: c.reply}
	ch <- provider.Event{Kind: provider.EventUsage, Usage: &provider.Usage{In: 70, Out: 7}}
	close(ch)
	return ch, nil
}

func TestRolesIntegrate(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner, Getenv: func(string) string { return "" }}
	d := &checker{reply: `{"results": [{"file": "spec.md", "pass": false, "notes": "no hello"}]}`}
	expect := func(want int, text string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{d}}
		if code := a.Run(args); code != want || !strings.Contains(out.String(), text) {
			t.Fatalf("%v: exit %d, want %d with %q\n%s", args, code, want, text, out.String())
		}
	}
	git := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", args, out)
		}
	}
	root := filepath.Join(env.Cwd, ".moons")
	put(t, root, map[string]string{"moons/w1/moon.yaml": moonFile("w1", "sonnet") + "role: worker\n"})
	expect(ExitInvalid, "usage: moons roles integrate", "roles", "integrate")
	expect(ExitInvalid, "it has 0", "roles", "integrate", "w1")
	put(t, root, map[string]string{"moons/orch/moon.yaml": moonFile("orch", "sonnet") + "role: orchestrator\n"})
	expect(ExitError, "no plan found", "roles", "integrate", "w1")
	put(t, env.Cwd, map[string]string{
		".plan/plan.yml":                         "version: 2\n",
		".plan/spec.md":                          "Write hello.",
		".plan/stories/US-1/README.md":           "# US-1: S\n\n**Depends on:** None\n\n## Spec\n- [spec](../../spec.md)\n",
		".plan/stories/US-1/streams/1/README.md": "# US-1 · Stream 1: First\n\n**Depends on:** None\n",
	})
	git(env.Cwd, "init", "-q")
	git(env.Cwd, "add", ".")
	git(env.Cwd, "commit", "-qm", "x")
	expect(ExitError, "w1 has no worktree", "roles", "integrate", "w1")
	expect(ExitOK, "", "roles", "assign", "w1", "--stream", "us-1-s1")
	tree := (&App{Env: env}).worktrees().List()[0].Path
	put(t, tree, map[string]string{"new.txt": "hello"})
	git(tree, "add", ".")
	git(tree, "commit", "-qm", "work")
	st := store.New(filepath.Join(root, "state"))
	if err := st.Pause("orch", store.Pause{}); err != nil {
		t.Fatal(err)
	}
	expect(ExitError, "orch is paused", "roles", "integrate", "w1")
	expect(ExitOK, "orch can go on", "resume", "orch")
	expect(ExitError, "FAIL  spec.md: no hello", "roles", "integrate", "w1")
	expect(ExitOK, "stream us-1-s1 failed its check on", "roles", "status")
	expect(ExitOK, `"reason": "doesn't match spec.md"`, "roles", "status", "--json")
	d.reply = strings.Replace(d.reply, "false", "true", 1)
	expect(ExitOK, "merged on the local branch moons/integrate; w1 is free", "roles", "integrate", "w1")
	expect(ExitOK, "1 stream(s) done", "roles", "status")
	if _, err := os.Stat(filepath.Join(env.Cwd, "new.txt")); err == nil {
		t.Error("the main checkout changed")
	}
	for _, r := range d.reqs {
		if len(r.MCP)+len(r.AllowedTools) > 0 {
			t.Error("the check had tools")
		}
	}
	expect(ExitOK, "orch", "usage")
	if recs, err := st.Log("orch"); err != nil || len(recs) != 2 || recs[0].Usage == nil || recs[0].Usage.In != 70 || recs[0].Role != store.RoleSystem {
		t.Errorf("%+v %v", recs, err)
	}
}

// US-46: integrate warns on stderr and keeps stdout and its exit codes.
func TestRolesIntegrateDeprecated(t *testing.T) {
	var out, errb bytes.Buffer
	a := &App{Stdout: &out, Stderr: &errb, Env: Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner}}
	if code := a.Run([]string{"roles", "integrate"}); code != ExitInvalid {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(errb.String(), "`roles integrate` is deprecated") || !strings.Contains(errb.String(), "/approve") {
		t.Errorf("stderr %q", errb.String())
	}
	if out.Len() != 0 {
		t.Errorf("stdout %q", out.String())
	}
}
