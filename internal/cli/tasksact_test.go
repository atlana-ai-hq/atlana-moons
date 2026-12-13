package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// TestTaskActionsThroughServe runs `moons tasks approve|reject|cancel|
// discard` against a real `moons serve` (US-48), with an attached client
// that delegates and allows the scripts.
func TestTaskActionsThroughServe(t *testing.T) {
	ta := newTaskApp(t)
	run, err := os.MkdirTemp("", "mt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(run) })
	ta.env.LogDir = t.TempDir()
	ta.env.Getenv = func(k string) string {
		if k == "XDG_RUNTIME_DIR" {
			return run
		}
		return ""
	}
	cli := func(want int, text string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		a := &App{Stdout: &out, Stderr: &out, Env: ta.env}
		if code := a.Run(append([]string{"tasks"}, args...)); code != want || !strings.Contains(out.String(), text) {
			t.Fatalf("%v: exit %d, want %d with %q\n%s", args, code, want, text, out.String())
		}
	}
	// Without a server, actions say how to do it instead.
	cli(ExitError, "no moons serve is running", "approve", "t_000000000000")
	cli(ExitInvalid, "invalid task id", "cancel", "nope")
	cli(ExitInvalid, "usage", "reject", "t_000000000000")
	cli(ExitInvalid, "usage", "resolve", "t_000000000000", "dev")

	ctx, stop := context.WithCancel(context.Background())
	var errOut syncBuf
	srv := &App{Stdout: &syncBuf{}, Stderr: &errOut, Env: ta.env, Drivers: []provider.Driver{quiet{}}, ServeContext: ctx}
	code := make(chan int, 1)
	go func() { code <- srv.Run([]string{"serve"}) }()
	s := &served{app: srv, errOut: &errOut, code: code, stop: stop}
	for i := 0; i < 300 && !srv.serving(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	defer s.shutdown(t)
	rem := dialServe(t, s)
	go func() {
		for r := range rem.Approvals().Requests() {
			r.Reply <- true
		}
	}()
	d := rem.Delegator()
	start := func(prompt string) string {
		t.Helper()
		m, _, err := d.Delegate(context.Background(), "dev", prompt, "dev")
		if err != nil {
			t.Fatal(err)
		}
		drainMoon(m)
		waitReport(t, d, m.Name())
		return m.Name()
	}
	first := start("first")
	cli(ExitOK, "is merged into", "approve", first, "looks good")
	if out, _ := exec.Command("git", "-C", ta.env.Cwd, "log", "--oneline", "-1").Output(); !strings.Contains(string(out), first) {
		t.Errorf("not merged: %s", out)
	}
	cli(ExitError, "", "approve", first) // already approved

	second := start("second")
	// US-50: resolve reaches the server, which refuses a task that never
	// conflicted; a resolver of an unknown moon is refused too.
	cli(ExitError, "not_resolvable", "resolve", second)
	cli(ExitError, "not_resolvable", "resolve", second, "@dev")
	cli(ExitError, "unknown_moon", "resolve", second, "@nobody")
	cli(ExitOK, "sent back", "reject", second, "do", "it", "again")
	waitReport(t, d, second)
	cli(ExitOK, "cancelled", "cancel", second)
	cli(ExitOK, "discarded", "discard", second)
	cli(ExitError, "", "resume", second)
}

// waitReport waits for task id's next report on an attached client.
func waitReport(t *testing.T, d tui.Delegator, id string) {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case u := <-d.Updates():
			if u.ID == id && u.Report != nil {
				return
			}
		case <-timeout:
			t.Fatalf("no report from %s", id)
		}
	}
}
