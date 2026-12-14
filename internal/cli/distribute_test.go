package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/orchestrator"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// TestDistributeThroughServe (US-47): `moons roles distribute` starts the
// plan's ready stream as a task in the running serve; approving it finishes
// the stream and the one that waited for it is offered next.
func TestDistributeThroughServe(t *testing.T) {
	ta := newTaskApp(t)
	env := &ta.env
	run, err := os.MkdirTemp("", "md")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(run) })
	env.LogDir = t.TempDir()
	env.Getenv = func(k string) string {
		if k == "XDG_RUNTIME_DIR" {
			return run
		}
		return ""
	}
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/lead/moon.yaml": moonFile("lead", "sonnet") + "role: orchestrator\n",
		"moons/dev/moon.yaml":  moonFile("dev", "sonnet") + "role: worker\naccess: write\nscripts:\n  - {name: edit, run: sh -c 'echo task >> a.txt'}\n",
	})
	put(t, env.Cwd, map[string]string{
		".plan/plan.yml":                                   "version: 2\n",
		".plan/stories/US-1/README.md":                     "# US-1: S\n\n**Depends on:** None\n",
		".plan/stories/US-1/streams/1/README.md":           "# US-1 · Stream 1: First\n\n**Depends on:** None\n",
		".plan/stories/US-1/streams/1/milestones/1/1.1.md": "- [ ] FIRST-TASK\n",
		".plan/stories/US-1/streams/2/README.md":           "# US-1 · Stream 2: Second\n\n**Depends on:** Stream 1\n",
	})
	for _, args := range [][]string{{"add", "."}, {"commit", "-qm", "plan"}} {
		if out, err := exec.Command("git", append([]string{"-C", env.Cwd}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	cli := func(want int, text string, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		a := &App{Stdout: &out, Stderr: &out, Env: *env}
		if code := a.Run(args); code != want || !strings.Contains(out.String(), text) {
			t.Fatalf("%v: exit %d, want %d with %q\n%s", args, code, want, text, out.String())
		}
		return out.String()
	}
	cli(ExitError, "dev would get stream us-1-s1: First", "roles", "distribute")

	ctx, stop := context.WithCancel(context.Background())
	var errOut syncBuf
	srv := &App{Stdout: &syncBuf{}, Stderr: &errOut, Env: *env, Drivers: []provider.Driver{quiet{}}, ServeContext: ctx}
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

	out := cli(ExitOK, "dev started on stream us-1-s1: First", "roles", "distribute")
	id := out[strings.Index(out, "(task ")+6:][:14]
	waitReport(t, d, id)
	tk, err := srv.tasksDir().Load(id)
	if err != nil || tk.Parent.Kind != "plan" || tk.Parent.ID != "us-1-s1" || !strings.Contains(tk.Prompt, "FIRST-TASK") {
		t.Fatalf("task %+v %v", tk, err)
	}
	// dev is busy, and us-1-s2 waits for us-1-s1.
	cli(ExitOK, "nothing was assigned", "roles", "distribute")

	// Through an attached client too: /distribute's request.
	text, err := d.(tui.Distributor).Distribute(context.Background(), true)
	if err != nil || !strings.Contains(text, "stream us-1-s2 waits for us-1-s1") {
		t.Fatalf("dry %q %v", text, err)
	}

	cli(ExitOK, "is merged into", "tasks", "approve", id)
	out = cli(ExitOK, "", "roles", "status", "--json")
	var st struct {
		Done int                           `json:"done"`
		Jobs []struct{ ID, Status string } `json:"jobs"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if st.Done != 1 || len(st.Jobs) != 1 || st.Jobs[0].ID != "us-1-s2" || st.Jobs[0].Status != "queued" {
		t.Fatalf("after approve %s", out)
	}
	b, _ := os.ReadFile(filepath.Join(env.Cwd, ".moons", "state", "roles", "queue.json"))
	if !strings.Contains(string(b), `"us-1-s1"`) {
		t.Errorf("queue %s", b)
	}
	out = cli(ExitOK, "dev started on stream us-1-s2: Second", "roles", "distribute")
	// Let the second task report, so it doesn't write while the folder goes.
	waitReport(t, d, out[strings.Index(out, "(task ")+6:][:14])
}

// An approved stream task makes `roles status` count the stream as done
// even before the app writes queue.json (US-47; the release run hit it).
func TestStatusSeesApprovedStreamTasks(t *testing.T) {
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner}
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/lead/moon.yaml": moonFile("lead", "sonnet") + "role: orchestrator\n",
		"moons/dev/moon.yaml":  moonFile("dev", "sonnet") + "role: worker\n",
	})
	put(t, env.Cwd, map[string]string{
		".plan/plan.yml":                         "version: 2\n",
		".plan/stories/US-1/README.md":           "# US-1: S\n\n**Depends on:** None\n",
		".plan/stories/US-1/streams/1/README.md": "# US-1 · Stream 1: First\n\n**Depends on:** None\n",
	})
	a := &App{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, Env: env}
	tk, err := task.New("dev", "x", orchestrator.StreamParent("us-1-s1"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	tk.Status = task.Approved
	if err := a.tasksDir().Save(tk); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a.Stdout = &out
	if code := a.Run([]string{"roles", "status", "--json"}); code != ExitOK || !strings.Contains(out.String(), `"done": 1`) {
		t.Errorf("exit %d\n%s", code, out.String())
	}
}
