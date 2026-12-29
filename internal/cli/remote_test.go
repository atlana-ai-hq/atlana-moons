package cli

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/remotepr"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// US-35: which PR an approval opens. A task gets its own; a goal's step
// opens none until the goal is done, then the goal gets one; a resolver
// opens the PR of the task it resolves.
func TestPublishPicksThePR(t *testing.T) {
	var mu sync.Mutex
	var heads []string
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		all := strings.Join(args, " ")
		switch {
		case name == "git" && strings.Contains(all, "remote get-url"):
			return []byte("https://github.com/acme/widgets.git"), nil
		case name == "git" && strings.Contains(all, "ls-remote"):
			return nil, errors.New("exit status 2") // no such branch yet
		case name == "gh" && strings.HasPrefix(all, "pr create"):
			mu.Lock()
			for i, v := range args {
				if v == "--head" {
					heads = append(heads, args[i+1])
				}
			}
			mu.Unlock()
			return []byte("https://github.com/acme/widgets/pull/1\n"), nil
		}
		return nil, nil
	}
	dir := t.TempDir()
	a := &App{Env: Env{Cwd: dir}}
	tk := &appTasks{a: a, log: slog.New(slog.DiscardHandler), updates: make(chan tui.TaskUpdate, 16),
		pub: remotepr.New(remotepr.Config{Root: dir, Remote: moonspec.Remote{PR: true, Base: "develop"}, Run: run,
			LookPath: func(string) (string, error) { return "gh", nil }})}
	g := goal.Goal{ID: "g_0123456789ab", Request: "ship the settings page", Status: goal.Running}
	if err := a.goalsDir().Save(g); err != nil {
		t.Fatal(err)
	}
	approved := func(id string, parent task.Parent, resolves string) task.Task {
		return task.Task{ID: id, Prompt: "do " + id, Parent: parent, Status: task.Approved, Merge: "0123456789abcdef0123456789abcdef01234567", Into: "feature", Resolves: resolves}
	}
	note := func() string {
		select {
		case u := <-tk.updates:
			return u.Note
		case <-time.After(5 * time.Second):
			t.Fatal("no note")
			return ""
		}
	}
	tk.publish(approved("t_aaaaaaaaaaaa", task.FromChat("moon-a"), ""))
	if n := note(); !strings.Contains(n, "opened https://github.com/acme/widgets/pull/1 for t_aaaaaaaaaaaa") {
		t.Errorf("note %q", n)
	}
	step := approved("t_bbbbbbbbbbbb", task.Parent{Kind: "goal", ID: g.ID}, "")
	tk.publish(step) // the goal isn't done
	g.Status = goal.Done
	if err := a.goalsDir().Save(g); err != nil {
		t.Fatal(err)
	}
	tk.publish(step)
	if n := note(); !strings.Contains(n, "for "+g.ID) {
		t.Errorf("note %q", n)
	}
	// US-52: a done sub-goal opens none while its parent runs; once the
	// parent is done too, the parent opens its PR.
	top := goal.Goal{ID: "g_aaaaaaaaaaaa", Request: "ship the account area", Status: goal.Running}
	sub := goal.Goal{ID: "g_bbbbbbbbbbbb", Request: "the settings UI", Status: goal.Done, Parent: &goal.Ref{Goal: top.ID, Step: 1}}
	for _, x := range []goal.Goal{top, sub} {
		if err := a.goalsDir().Save(x); err != nil {
			t.Fatal(err)
		}
	}
	subStep := approved("t_ffffffffffff", task.Parent{Kind: "goal", ID: sub.ID}, "")
	tk.publish(subStep)
	top.Status = goal.Done
	if err := a.goalsDir().Save(top); err != nil {
		t.Fatal(err)
	}
	tk.publish(subStep)
	if n := note(); !strings.Contains(n, "for "+top.ID) {
		t.Errorf("note %q", n)
	}
	tk.publish(approved("t_cccccccccccc", task.FromChat("moon-a"), "t_dddddddddddd"))
	if n := note(); !strings.Contains(n, "for t_dddddddddddd") {
		t.Errorf("note %q", n)
	}
	tk.publish(task.Task{ID: "t_eeeeeeeeeeee", Status: task.Approved}) // changed nothing
	// A goal that closed after its last approval opens its PR then, also when
	// its last step is a sub-goal.
	late := goal.Goal{ID: "g_cccccccccccc", Request: "late", Status: goal.Done, Steps: []goal.Step{{N: 1, GoalID: "g_dddddddddddd"}}}
	inner := goal.Goal{ID: "g_dddddddddddd", Request: "inner", Status: goal.Done, Parent: &goal.Ref{Goal: late.ID, Step: 1}, Steps: []goal.Step{{N: 1, TaskID: "t_999999999999"}}}
	for _, x := range []goal.Goal{late, inner} {
		if err := a.goalsDir().Save(x); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.tasksDir().Save(approved("t_999999999999", task.Parent{Kind: "goal", ID: inner.ID}, "")); err != nil {
		t.Fatal(err)
	}
	(&appGoals{a: a, tasks: tk}).closed(late.ID, "")
	if n := note(); !strings.Contains(n, "for "+late.ID) {
		t.Errorf("note %q", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(heads, " "); got != "moons/pr-t_aaaaaaaaaaaa moons/pr-"+g.ID+" moons/pr-"+top.ID+" moons/pr-t_dddddddddddd moons/pr-"+late.ID {
		t.Errorf("PR heads %s", got)
	}
}
