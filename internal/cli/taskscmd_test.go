package cli

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
)

// tasksApp is an app over a project with three tasks: one working, one
// approved long ago and one cancelled just now.
func tasksApp(t *testing.T) (*App, *bytes.Buffer, *bytes.Buffer, []task.Task) {
	t.Helper()
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LogDir: t.TempDir(), Getenv: func(string) string { return "" }}
	var out, errb bytes.Buffer
	a := &App{Stdout: &out, Stderr: &errb, Env: env}
	now := time.Now()
	var ts []task.Task
	for i, st := range []task.Status{task.Working, task.Approved, task.Cancelled} {
		tk, err := task.New("moon-dev", "do thing "+string(st), task.FromChat("moon-lead"), now.Add(-time.Duration(i)*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		tk.Status = st
		tk.UpdatedAt = now
		if st == task.Approved {
			tk.UpdatedAt = now.Add(-40 * 24 * time.Hour)
			tk.Report = "made the thing"
		}
		if err := a.tasksDir().Save(tk); err != nil {
			t.Fatal(err)
		}
		ts = append(ts, tk)
	}
	if err := a.tasksDir().Moon(ts[0].ID).Append("moon-dev", store.Record{Role: "user", Text: "do thing working"}); err != nil {
		t.Fatal(err)
	}
	return a, &out, &errb, ts
}

// US-49: show gives a goal's task its goal's tokens and budget.
func TestTaskShowGoalBudget(t *testing.T) {
	a, out, _, _ := tasksApp(t)
	g := goal.Goal{ID: goal.NewID(), Orchestrator: "moon-lead", Status: goal.Stopped, StopReason: goal.StopBudget, Budget: 200000, Spent: map[string]int{"t_a": 150000, "t_b": 60000}}
	if err := a.goalsDir().Save(g); err != nil {
		t.Fatal(err)
	}
	tk, _ := task.New("moon-dev", "step one", task.Parent{Kind: "goal", ID: g.ID, Chat: "moon-lead"}, time.Now())
	if err := a.tasksDir().Save(tk); err != nil {
		t.Fatal(err)
	}
	a.Run([]string{"tasks", "show", tk.ID})
	if !strings.Contains(out.String(), g.ID+": 210k of 200k tokens; stopped at its budget") || !strings.Contains(out.String(), "goal "+g.ID+" (moon-lead)") {
		t.Errorf("show:\n%s", out)
	}
	for _, c := range []struct {
		g    goal.Goal
		want string
	}{
		{goal.Goal{ID: "g_1", Budget: 1500000, Spent: map[string]int{"t": 1000}}, "g_1: 1k of 1.5M tokens"},
		{goal.Goal{ID: "g_2", Spent: map[string]int{"t": 900}}, "g_2: 900 tokens, no budget"},
	} {
		if got := goalTokens(c.g); got != c.want {
			t.Errorf("%q", got)
		}
	}
}

func TestTasksList(t *testing.T) {
	a, out, _, ts := tasksApp(t)
	if code := a.Run([]string{"tasks"}); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out.String(), ts[0].ID) || strings.Contains(out.String(), ts[1].ID) || !strings.Contains(out.String(), "moon-lead") {
		t.Errorf("open tasks only:\n%s", out)
	}
	out.Reset()
	a.Run([]string{"tasks", "--all", "--json"})
	var got []task.Task
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || len(got) != 3 {
		t.Fatalf("json %v %s", err, out)
	}
}

func TestTasksEmpty(t *testing.T) {
	a, out, _, _ := tasksApp(t)
	a.Env.Cwd = t.TempDir()
	a.Run([]string{"tasks"})
	if !strings.Contains(out.String(), "no tasks") {
		t.Errorf("%s", out)
	}
	out.Reset()
	a.Run([]string{"tasks", "--json"})
	if strings.TrimSpace(out.String()) != "[]" {
		t.Errorf("json %q", out)
	}
}

func TestTaskShowAndLog(t *testing.T) {
	a, out, errb, ts := tasksApp(t)
	a.Run([]string{"tasks", "show", ts[1].ID})
	for _, w := range []string{ts[1].ID, "approved", "moons/task-" + ts[1].ID, "do thing approved", "made the thing"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("show lacks %q:\n%s", w, out)
		}
	}
	out.Reset()
	a.Run([]string{"tasks", "show", ts[1].ID, "--json"})
	var got task.Task
	if json.Unmarshal(out.Bytes(), &got) != nil || got.ID != ts[1].ID {
		t.Errorf("json %s", out)
	}
	out.Reset()
	a.Run([]string{"tasks", "log", ts[0].ID})
	if !strings.Contains(out.String(), "do thing working") {
		t.Errorf("log %s", out)
	}
	for _, args := range [][]string{{"tasks", "show", "t_000000000000"}, {"tasks", "show", "../../etc"}} {
		errb.Reset()
		if code := a.Run(args); code != ExitError || !strings.Contains(errb.String(), "task") {
			t.Errorf("%v: exit %d %s", args, code, errb)
		}
	}
	if code := a.Run([]string{"tasks", "show"}); code != ExitInvalid {
		t.Errorf("no id: exit %d", code)
	}
	if code := a.Run([]string{"tasks", "bogus"}); code != ExitInvalid {
		t.Errorf("bogus: exit %d", code)
	}
}

func TestTasksPrune(t *testing.T) {
	a, out, errb, ts := tasksApp(t)
	a.Run([]string{"tasks", "prune", "--dry-run"})
	if !strings.Contains(out.String(), "would remove "+ts[1].ID) || strings.Contains(out.String(), ts[2].ID) {
		t.Fatalf("dry run %s", out)
	}
	if _, err := os.Stat(a.tasksDir().Path(ts[1].ID)); err != nil {
		t.Fatal("dry run removed it")
	}
	// A running serve blocks a real prune.
	if err := os.MkdirAll(filepath.Dir(a.socketPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", a.socketPath())
	if err != nil {
		t.Skip("no unix socket:", err)
	}
	if code := a.Run([]string{"tasks", "prune"}); code != ExitError || !strings.Contains(errb.String(), "moons serve is running") {
		t.Errorf("serving: exit %d %s", code, errb)
	}
	l.Close()
	out.Reset()
	if code := a.Run([]string{"tasks", "prune", "--older-than", "1h"}); code != ExitOK {
		t.Fatalf("exit %d %s", code, errb)
	}
	// The working task stays, and so does the one that ended just now.
	left := a.tasksDir().List()
	if len(left) != 2 || left[0].ID == ts[1].ID || left[1].ID == ts[1].ID {
		t.Errorf("left %+v\n%s", left, out)
	}
	if code := a.Run([]string{"tasks", "prune", "--older-than", "soon"}); code != ExitInvalid {
		t.Errorf("bad duration: exit %d", code)
	}
}
