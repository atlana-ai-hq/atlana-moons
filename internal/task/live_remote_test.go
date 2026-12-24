//go:build live

package task_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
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
//
// Another worker, a container for example: MOONS_LIVE_HOST names it,
// MOONS_LIVE_SSH_CONFIG is the ssh config that reaches it, MOONS_LIVE_BIN
// is moons there (default: moons on its PATH), and MOONS_LIVE_SHARED a
// folder both machines see at the same path, for the git remote.
func TestLiveRemote(t *testing.T) {
	host, sshArgs := "localhost", []string{"-T", "-o", "BatchMode=yes"}
	if h := os.Getenv("MOONS_LIVE_HOST"); h != "" {
		host = h
	}
	if c := os.Getenv("MOONS_LIVE_SSH_CONFIG"); c != "" {
		sshArgs = append(sshArgs, "-F", c)
	}
	if out, err := exec.Command("ssh", append(sshArgs, "-o", "ConnectTimeout=5", host, "true")...).CombinedOutput(); err != nil {
		t.Skipf("ssh %s doesn't work: %v %s", host, err, out)
	}
	bin := os.Getenv("MOONS_LIVE_BIN")
	if bin == "" && host != "localhost" {
		bin = "moons"
	}
	if bin == "" {
		if _, err := exec.LookPath("claude"); err != nil {
			t.Skip("claude not installed")
		}
		bin = filepath.Join(t.TempDir(), "moons")
		if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/moons").CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	shared := t.TempDir()
	if d := os.Getenv("MOONS_LIVE_SHARED"); d != "" {
		var err error
		if shared, err = os.MkdirTemp(d, "live-"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(shared) })
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	bare := filepath.Join(shared, "origin.git")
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
		cmd := exec.Command("ssh", append(sshArgs, "--", host, bin, "task-run")...)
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
	r, err := s.StartOn(context.Background(), task.Template{Spec: spec}, "Use your Write tool (not Bash) to create a file named hello.txt containing exactly the word hi. Reply with one short sentence.", task.User, moonspec.Worker{Host: host, Repo: "origin"})
	if err != nil {
		t.Fatal(err)
	}
	go func() { // the chat: nobody reads it otherwise
		for e := range r.Events() {
			if e.Kind == moon.EventWarning || e.Kind == moon.EventToolCall {
				t.Logf("event %d: %s %+v", e.Kind, e.Text, e.Tool)
			}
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
	if _, err := s.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(work, "hello.txt")); err != nil || len(b) == 0 {
		t.Errorf("hello.txt: %q %v", b, err)
	}
}

// waitForLong is waitFor for a real model.
func waitForLong(t *testing.T, s *task.Supervisor, id string, ok func(task.Update) bool) task.Update {
	t.Helper()
	return waitWithin(t, s, id, 5*time.Minute, ok)
}
