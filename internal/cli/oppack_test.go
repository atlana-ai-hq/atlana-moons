//go:build unix

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/ops"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
)

// The deterministic-only benchmark scenario with the Go pack and no script:
// inspect a task's branch, test, build and vet it. Providers count their calls.
func TestOpPackScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a module with an empty cache")
	}
	home := t.TempDir()
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env := Env{ConfigDir: t.TempDir(), Cwd: cwd, DataDir: t.TempDir(), LogDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner, Getenv: func(k string) string {
		switch k {
		case "HOME": // the build cache goes there, never to the user's
			return home
		case "PATH":
			return os.Getenv(k)
		}
		return ""
	}}
	if err := os.CopyFS(cwd, os.DirFS(filepath.Join("..", "..", "benchmarks", "recoverability", "fixture"))); err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(cwd, "init", "-q", "-b", "main")
	put(t, cwd, map[string]string{".gitignore": ".moons/state/\n"})
	git(cwd, "add", "-A")
	git(cwd, "commit", "-q", "-m", "fixture")

	p := &opProject{t: t}
	var stdout, stderr bytes.Buffer
	p.app = &App{Env: env, Stdout: &stdout, Stderr: &stderr, Drivers: []provider.Driver{counting{calls: &p.calls}}}

	// A task as moons makes it: its record, its branch and its worktree.
	tk, err := task.New("dev", "change the installer", task.User, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	tree, err := p.app.worktrees().AddTask(context.Background(), "dev", tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	put(t, tree.Dir, map[string]string{"extra_test.go": "package installer\n\nimport \"testing\"\n\nfunc TestExtra(t *testing.T) {}\n"})
	git(tree.Path, "add", "-A")
	git(tree.Path, "commit", "-q", "-m", "task")
	tip := git(tree.Path, "rev-parse", "HEAD")
	tk.Branch, tk.Base, tk.Commits = tree.Branch, tree.Base, []string{tip}
	if err := p.app.tasksDir().Save(tk); err != nil {
		t.Fatal(err)
	}

	run := func(op, in string, allow ...ops.Capability) ops.Result {
		t.Helper()
		d, err := p.app.dispatcher(slog.New(slog.DiscardHandler), nil)
		if err != nil {
			t.Fatal(err)
		}
		return d.Run(context.Background(), ops.Request{Operation: op, Input: json.RawMessage(in), Allow: append(allow, ops.Read)})
	}
	in := `{"task":"` + tk.ID + `"}`
	p.want(run("go.test", in, ops.Test, ops.Network), ops.Blocked, ops.CodePackNotEnabled)

	// Only a typed yes turns the pack on, and a pipe isn't a person.
	if code := p.app.op([]string{"enable", "go"}); code != ExitInvalid {
		t.Errorf("enabled without a terminal: exit %d", code)
	}
	if code := p.app.enablePack(strings.NewReader("y\n"), "go"); code != ExitInvalid {
		t.Errorf("enabled by y: exit %d", code)
	}
	p.want(run("go.test", in, ops.Test, ops.Network), ops.Blocked, ops.CodePackNotEnabled)
	if code := p.app.enablePack(strings.NewReader("yes\n"), "go"); code != ExitOK || !strings.Contains(stderr.String(), "go test -json") {
		t.Errorf("exit %d\n%s", code, stderr.String())
	}

	r := run("git.summary", in)
	p.want(r, ops.Success, "")
	if r.Snapshot.Head != tip || r.Snapshot.Dirty {
		t.Errorf("%+v", r.Snapshot)
	}
	p.want(run("git.diff", in), ops.Success, "")
	r = run("go.test", in, ops.Test, ops.Network)
	p.want(r, ops.Success, "")
	if r.Counts.Passed < 2 || r.Counts.Skipped != 0 || r.Snapshot.Head != tip {
		t.Errorf("%+v %+v", r.Counts, r.Snapshot)
	}
	p.want(run("go.build", in, ops.Build), ops.Success, "")
	p.want(run("go.vet", in, ops.Build), ops.Success, "")
	if n := p.calls.Load(); n != 0 {
		t.Errorf("%d provider calls", n)
	}

	// The command writes the raw output to a new file only.
	log := filepath.Join(t.TempDir(), "test.log")
	args := []string{"run", "go.test", "--allow", "test,network", "--input", in, "--log", log}
	stdout.Reset()
	if code := p.app.op(args); code != ExitOK || !strings.Contains(stdout.String(), "passed, 0 failed") {
		t.Errorf("exit %d\n%s%s", code, stdout.String(), stderr.String())
	}
	if b, err := os.ReadFile(log); err != nil || !strings.Contains(string(b), "TestExtra") {
		t.Errorf("%v %s", err, b)
	}
	if code := p.app.op(args); code != ExitInvalid {
		t.Errorf("wrote over a log: exit %d", code)
	}

	// The saved runs make one report, with no tool run again. Both the runs and
	// the report survive a new process: every call here makes its own store.
	var ids []string
	for _, r := range []ops.Result{run("git.summary", in), run("go.test", in, ops.Test, ops.Network), run("go.vet", in, ops.Build)} {
		if len(r.Artifacts) == 0 {
			t.Fatalf("%s wasn't saved: %q", r.Operation, r.NotSaved)
		}
		ids = append(ids, r.RunID)
	}
	report, _ := json.Marshal(map[string]string{"runs": strings.Join(ids, " "), "require": "go.test go.vet", "task": tk.ID, "head": tip})
	r = run("report.bundle", string(report))
	p.want(r, ops.Success, "")
	if n := p.calls.Load(); n != 0 {
		t.Errorf("%d provider calls", n)
	}
	stdout.Reset()
	if code := p.app.op([]string{"run", "run.read", "--input", `{"run":"` + ids[1] + `","log":true}`}); code != ExitOK || !strings.Contains(stdout.String(), "TestExtra") {
		t.Errorf("exit %d\n%s", code, stdout.String())
	}
	if s := git(cwd, "status", "--porcelain"); s != "" {
		t.Errorf("saving changed the project: %s", s)
	}
	// A manifest from the records alone, then the same Git answer reused, which
	// never counts as a fresh check.
	m := run("context.manifest", `{"task":"`+tk.ID+`"}`)
	// The fixture has no moon file, so only the task's limits are unknown.
	p.want(m, ops.Unknown, ops.CodeEvidenceIncomplete)
	if s := string(m.Output.(json.RawMessage)); strings.Count(s, `"code"`) != 1 || !strings.Contains(s, ops.CodeMoonNotFound) {
		t.Errorf("%s", s)
	}
	stdout.Reset()
	diffArgs := []string{"run", "git.diff", "--reuse", "--input", in}
	if code := p.app.op(diffArgs); code != ExitOK || strings.Contains(stdout.String(), "reused the result") {
		t.Errorf("exit %d\n%s", code, stdout.String())
	}
	stdout.Reset()
	if code := p.app.op(diffArgs); code != ExitOK || !strings.Contains(stdout.String(), "reused the result of op_") {
		t.Errorf("exit %d\n%s", code, stdout.String())
	}
	if n := p.calls.Load(); n != 0 {
		t.Errorf("%d provider calls", n)
	}
	put(t, tree.Dir, map[string]string{"extra_test.go": "package installer\n"})
	// An uncommitted edit: the delta can't list it, and says where to look.
	if r := run("context.manifest", `{"task":"`+tk.ID+`","since":"`+m.RunID+`"}`); !strings.Contains(string(r.Output.(json.RawMessage)), "uncommitted files changed") ||
		strings.Contains(string(r.Output.(json.RawMessage)), `"unchanged":true`) {
		t.Errorf("%s", r.Output)
	}
	p.want(run("report.bundle", string(report)), ops.Unknown, ops.CodeEvidenceIncomplete)

	if code := p.app.op([]string{"disable", "go"}); code != ExitOK {
		t.Errorf("disable: exit %d", code)
	}
	p.want(run("go.vet", in, ops.Build), ops.Blocked, ops.CodePackNotEnabled)
}
