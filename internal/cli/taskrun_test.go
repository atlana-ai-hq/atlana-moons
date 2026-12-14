package cli

import (
	"bytes"
	"strings"
	"testing"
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
