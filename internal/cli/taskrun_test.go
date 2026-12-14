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
