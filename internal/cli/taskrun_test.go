package cli

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// US-33: task-run takes no arguments and needs the task on stdin; a spec it
// refuses gets a failed line on stdout, for the moons on the other side.
func TestTaskRunCommand(t *testing.T) {
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: Env{Cwd: t.TempDir()}}
	if code := a.Run([]string{"task-run", "extra"}); code != ExitInvalid || !strings.Contains(out.String(), "usage: moons task-run") {
		t.Errorf("exit %d: %s", code, out.String())
	}
	out.Reset()
	a.Stdin = strings.NewReader(`{"v":9,"type":"task","body":{"id":"t_0123456789ab","branch":"main"}}` + "\n")
	if code := a.Run([]string{"task-run"}); code != ExitError || !strings.Contains(out.String(), `"type":"failed"`) || !strings.Contains(out.String(), "may only push") {
		t.Errorf("exit %d: %s", code, out.String())
	}
}

// A fresh worker has no state folder yet: task-run makes it for the clone.
func TestTaskRunMakesItsFolder(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: Env{Cwd: dir, LogDir: dir + "/state"}}
	a.Stdin = strings.NewReader(`{"v":9,"type":"task","body":{"id":"t_0123456789ab","branch":"moons/task-t_0123456789ab","repo_url":"/nowhere","base":"0123456789abcdef0123456789abcdef01234567","moon":"moon-b","prompt":"x"}}` + "\n")
	a.Run([]string{"task-run"})
	if strings.Contains(out.String(), "no such file") || !strings.Contains(out.String(), "clone") {
		t.Errorf("%s", out.String())
	}
}

// TestHelperTaskRun is a real `moons task-run` process, as ssh starts it.
func TestHelperTaskRun(t *testing.T) {
	state := os.Getenv("MOONS_TASK_RUN")
	if state == "" {
		return
	}
	a := &App{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		Env: Env{Cwd: state, LogDir: state, LookPath: exec.LookPath, Run: SystemRunner, Getenv: os.Getenv}}
	os.Exit(a.Run([]string{"task-run"}))
}

// When ssh goes away in the middle of a turn, both ends of task-run's pipes
// close. It must end by itself, remove its clone and push nothing the other
// side didn't hear of.
func TestTaskRunCleansUpWhenTheConnectionIsLost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	dir := t.TempDir()
	write := func(name, text string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("bin/claude", `#!/bin/sh
case "$1" in
--version) echo "9.9.9 (fake)"; exit;;
auth) echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"max"}'; exit;;
esac
cat >/dev/null
echo half > work.txt
while :; do
  echo '{"type":"stream_event","session_id":"s","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"tick "}}}'
  sleep 0.1
done
`, 0o755)
	write("work/.moons/moons/moon-dev/moon.yaml", `apiVersion: moons/v1
name: moon-dev
provider: claude
model: haiku
role: worker
access: write
context:
  max_tokens: 100000
goals:
  purpose: A test agent.
  tasks:
    - Write files
`, 0o644)
	env := append(os.Environ(), "HOME="+dir, "XDG_CONFIG_HOME="+dir, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_COMMITTER_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_EMAIL=t@example.com",
		"PATH="+filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = filepath.Join(dir, "work"), env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("add", ".")
	git("commit", "-qm", "first")
	bare := filepath.Join(dir, "origin.git")
	git("clone", "-q", "--bare", ".", bare)

	state := filepath.Join(dir, "state")
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperTaskRun$")
	cmd.Env = append(env, "MOONS_TASK_RUN="+state)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	fmt.Fprintf(in, `{"v":9,"type":"task","body":{"id":"t_0123456789ab","branch":"moons/task-t_0123456789ab","repo_url":%q,"base":%q,"moon":"moon-dev","prompt":"x"}}`+"\n", bare, git("rev-parse", "HEAD"))
	clones := func() []string {
		found, _ := filepath.Glob(filepath.Join(state, "run", "moons-task-*"))
		return found
	}
	lines := bufio.NewScanner(out)
	for lines.Scan() && !strings.Contains(lines.Text(), "tick") {
		if strings.Contains(lines.Text(), `"type":"failed"`) {
			t.Fatal(lines.Text())
		}
	}
	if len(clones()) != 1 {
		t.Fatalf("clones while it works: %v", clones())
	}
	out.Close() // ssh is gone
	in.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("task-run didn't end")
	}
	if code := cmd.ProcessState.ExitCode(); code != ExitError {
		t.Errorf("exit %d (%v)", code, cmd.ProcessState)
	}
	if left := clones(); len(left) != 0 {
		t.Errorf("clones left: %v", left)
	}
	if refs := git("-C", bare, "for-each-ref", "--format=%(refname)"); refs != "refs/heads/main" {
		t.Errorf("pushed: %s", refs)
	}
}
