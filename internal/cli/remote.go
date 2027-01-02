package cli

// US-35: approved work leaves the machine as a PR when the project's
// moons.yaml says remote: {pr: true}.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/remotepr"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// publisher is the project's PR publisher; nil when remote: asks for none.
func (a *App) publisher(queue *approve.Queue, tell func(remotepr.Work, string)) *remotepr.Publisher {
	res, err := moonspec.Load(a.roots(""))
	if err != nil || res.Settings.Remote == nil {
		return nil
	}
	run := a.Env.Run
	if run == nil {
		run = SystemRunner
	}
	return remotepr.New(remotepr.Config{
		Root: a.Env.Cwd, Remote: *res.Settings.Remote, Log: queue, Tell: tell, LookPath: a.lookPath(),
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if a.hold != nil { // a push from a repository that isn't the workspace's any more
				if err := a.hold.Check(ctx); err != nil {
					return nil, err
				}
			}
			return run(ctx, name, args...)
		},
	})
}

// publish opens the PR of an approved task, or of the goal its approval
// finished. A goal's steps open none of their own, nor do sub-goals: the
// user's goal at the top opens one once it is done (US-52); a resolver
// opens the one of the task it resolves.
func (t *appTasks) publish(tk task.Task) {
	if t.pub == nil || tk.Status != task.Approved || tk.Merge == "" {
		return
	}
	w := remotepr.Work{ID: tk.ID, TaskID: tk.ID, Chat: tk.Parent.Chat, Commit: tk.Merge, Into: tk.Into,
		Title: firstLine(tk.Prompt), Body: prBody(tk.Report, tk.Commits)}
	switch {
	case tk.Parent.Kind == "goal":
		g, err := t.a.goalsDir().Get(tk.Parent.ID)
		for err == nil && g.Status == goal.Done && g.Parent != nil {
			g, err = t.a.goalsDir().Get(g.Parent.Goal)
		}
		if err != nil || g.Status != goal.Done {
			return
		}
		w.ID, w.GoalID, w.Title = g.ID, g.ID, firstLine(g.Request)
		w.Body = prBody(i18n.Sprintf("Goal %s: every step is merged.", g.ID), nil)
	case tk.Resolves != "":
		w.ID = tk.Resolves
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		url, err := t.pub.Publish(ctx, w)
		switch {
		case err != nil:
			t.tellPR(w, i18n.Sprintf("no PR for %s: %v. The local merge stands.", w.ID, err))
		case url != "":
			text := i18n.Sprintf("opened %s for %s", url, w.ID)
			if t.a.remoteMerge() {
				text += "; " + i18n.T("it merges on the host once every check passes")
			}
			t.tellPR(w, text)
		}
	}()
}

// remoteMerge reports whether moons.yaml says merge: on_green.
func (a *App) remoteMerge() bool {
	res, err := moonspec.Load(a.roots(""))
	return err == nil && res.Settings.Remote != nil && res.Settings.Remote.MergeOn()
}

// stopPR stops watching PRs, for when the app quits; they stay open.
func (t *appTasks) stopPR() {
	if t.pub != nil {
		t.pub.Stop()
	}
}

// tellPR puts a note about w's PR in the chat that delegated it.
func (t *appTasks) tellPR(w remotepr.Work, text string) {
	select {
	case t.updates <- tui.TaskUpdate{ID: w.TaskID, Chat: w.Chat, Note: text}:
	default:
		t.log.Warn("PR note dropped", "work", w.ID)
	}
}

// Remote implements tui.Remoter: /remote, /remote on, /remote off.
func (t *appTasks) Remote(arg string) (string, error) {
	if t.pub == nil {
		return "", i18n.New("remote PRs are off: set remote: {pr: true} in the project's moons.yaml")
	}
	switch arg {
	case "":
	case "on":
		t.pub.SetOff(false)
	case "off":
		t.pub.SetOff(true)
	default:
		return "", i18n.New("usage: /remote [on|off]")
	}
	return t.pub.Status(), nil
}

// prBody is a PR's body: moons' report and the commits, never a tool's
// output.
func prBody(report string, commits []string) string {
	var b strings.Builder
	b.WriteString(i18n.T("Opened by moons for work you approved."))
	b.WriteString("\n\n")
	if report != "" {
		b.WriteString(report + "\n\n")
	}
	if len(commits) > 0 {
		fmt.Fprintf(&b, "Commits: %s\n", strings.Join(commits, ", "))
	}
	return b.String()
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}
