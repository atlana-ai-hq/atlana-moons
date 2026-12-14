package cli

import (
	"context"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/task"
)

// US-33: the worker is reached with the user's ssh, in batch mode, with the
// host after -- so it can't be read as an option.
func TestSSHDial(t *testing.T) {
	var argv []string
	a := &App{Env: Env{Command: func(name string, args ...string) *exec.Cmd {
		argv = append([]string{name}, args...)
		return exec.Command("cat") // echoes stdin back, like a task-run that answers
	}}}
	p, err := a.sshDial(context.Background(), "ci@build-box")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got := strings.Join(argv, " "); got != "ssh -T -o BatchMode=yes -o ForwardAgent=no -- ci@build-box moons task-run" {
		t.Errorf("argv %q", got)
	}
	if _, err := io.WriteString(p.In, "hello\n"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 6)
	if _, err := io.ReadFull(p.Out, buf); err != nil || string(buf) != "hello\n" {
		t.Errorf("read %q %v", buf, err)
	}
	if _, err := a.sshDial(context.Background(), "-oProxyCommand=x"); !task.IsCode(err, task.CodeUnknownWorker) {
		t.Errorf("option host: %v", err)
	}
}

// An unknown worker is refused before anything starts.
func TestDelegateOnUnknownWorker(t *testing.T) {
	dir := t.TempDir()
	a := &App{Env: Env{Cwd: dir, LogDir: filepath.Join(dir, "log")}}
	tk := &appTasks{a: a}
	if _, _, err := tk.DelegateOn(context.Background(), "moon-b", "x", "", "nope"); !task.IsCode(err, task.CodeUnknownWorker) {
		t.Errorf("err %v", err)
	}
}
