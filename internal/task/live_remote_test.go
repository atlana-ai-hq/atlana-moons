//go:build live

package task_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

// TestLiveRemote runs a task on `ssh localhost` (US-33): this checkout's
// moons is built and started over ssh as task-run, which clones a bare
// origin, runs the moon on the real claude and pushes its branch; approving
// fetches it and merges here. Needs ssh to localhost without a password
// (macOS: System Settings › General › Sharing › Remote Login) and claude
// logged in. HOME stays real: ssh and claude need it.
func TestLiveRemote(t *testing.T) {
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude not installed")
	}
	if out, err := exec.Command("ssh", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "localhost", "true").CombinedOutput(); err != nil {
		t.Skipf("ssh localhost doesn't work: %v %s", err, out)
	}
	bin := filepath.Join(t.TempDir(), "moons")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/moons").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	bare := filepath.Join(t.TempDir(), "origin.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "main", bare).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	work := t.TempDir()
	files := map[string]string{
		"README.md":  "# demo\n",
		".gitignore": ".moons/state/\n",
		".moons/moons/moon-dev/moon.yaml": `apiVersion: moons/v1
name: moon-dev
provider: claude
model: haiku
role: worker
access: write
context:
  max_tokens: 100000
goals:
  purpose: A test agent. Do exactly what the user asks with your tools; never ask questions.
  tasks:
    - Write files
`,
	}
	for name, text := range files {
		path := filepath.Join(work, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run(t, work, "init", "-q", "-b", "main")
	run(t, work, "add", ".")
	run(t, work, "commit", "-qm", "first")
	run(t, work, "remote", "add", "origin", bare)
	run(t, work, "push", "-q", "-u", "origin", "main")

	dial := func(_ context.Context, host string) (*task.Pipe, error) {
		cmd := exec.Command("ssh", "-T", "-o", "BatchMode=yes", "--", host, bin, "task-run")
		in, err := cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		return &task.Pipe{In: in, Out: io.Reader(out), Close: func() { _ = in.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }}, nil
	}
	s := task.NewSupervisor(task.Config{
		Store: task.Store{Dir: filepath.Join(work, ".moons", "state")},
		Trees: &worktree.Manager{Root: work, LookPath: exec.LookPath, Run: gitRun},
		Dial:  dial,
	})
	defer s.Stop()
	spec := moonspec.Moon{Name: "moon-dev", Provider: "claude", Model: "haiku", Access: "write"}
	r, err := s.StartOn(context.Background(), task.Template{Spec: spec}, "Create a file named hello.txt containing exactly the word hi. Reply with one short sentence.", task.User, moonspec.Worker{Host: "localhost", Repo: "origin"})
	if err != nil {
		t.Fatal(err)
	}
	go func() { // the chat: nobody reads it otherwise
		for range r.Events() {
		}
	}()
	u := waitForLong(t, s, r.Name(), func(u task.Update) bool {
		return u.Task.Status == task.Reported || u.Task.Status == task.Failed || u.Task.Status == task.Paused
	})
	if u.Task.Status != task.Reported || u.Report == nil || u.Report.Commit == "" {
		t.Fatalf("task %s, report %+v", u.Task.Status, u.Report)
	}
	if got := run(t, bare, "rev-parse", "refs/heads/"+task.Branch(r.Name())); got != u.Report.Commit {
		t.Errorf("origin's branch at %s, want %s", got, u.Report.Commit)
	}
	if _, err := s.Approve(context.Background(), r.Name(), ""); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(work, "hello.txt")); err != nil || len(b) == 0 {
		t.Errorf("hello.txt: %q %v", b, err)
	}
}
