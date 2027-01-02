package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// taskAction is `moons tasks approve|reject|cancel|discard|resume <id>`
// (US-48), and `moons tasks resolve <id> [@moon]` (US-50): one request to the running `moons serve`, which answers it as
// it answers the TUI's chat commands and logs who answered.
func (a *App) taskAction(verb string, args []string) int {
	need := 1
	if verb == "reject" {
		need = 2
	}
	resolveWith := ""
	if verb == "resolve" && len(args) == 2 && strings.HasPrefix(args[1], "@") && len(args[1]) > 1 {
		resolveWith, args = args[1][1:], args[:1]
	}
	if len(args) < need || (verb != "approve" && verb != "reject" && len(args) != 1) {
		a.tasksUsage()
		return ExitInvalid
	}
	id, text := args[0], strings.Join(args[1:], " ")
	if !task.ValidID(id) {
		a.errorf(i18n.Sprintf("invalid task id %q", id))
		return ExitInvalid
	}
	rw, err := a.dialServer()
	if err != nil {
		a.errorf(i18n.Sprintf("no moons serve is running for this project; open moons and use /%s there, or start moons serve", verb))
		return ExitError
	}
	host, _ := os.Hostname()
	rem, err := session.Dial(rw, "moons tasks", host)
	if err != nil {
		rw.Close()
		a.errorf(termtext.Clean(err.Error()))
		return ExitError
	}
	defer rem.Close()
	d, ctx := rem.Delegator(), context.Background()
	var msg string
	// This command is new to the task: it can only name what the task offers
	// now, not what the person read before.
	commit := ""
	for _, t := range d.Tasks() {
		if t.Name() == id {
			commit = tui.FactsOf(t).Commit
		}
	}
	switch verb {
	case "approve":
		var m tui.TaskMerge
		if m, err = d.Approve(ctx, id, commit, text); err == nil {
			msg = approvedText(id, m)
		}
	case "reject":
		err, msg = d.Reject(ctx, id, commit, text), i18n.Sprintf("task %s is sent back with your feedback", id)
	case "cancel":
		err, msg = d.Cancel(ctx, id), i18n.Sprintf("task %s is cancelled; its branch stays", id)
	case "discard":
		err, msg = d.Discard(ctx, id), i18n.Sprintf("task %s is discarded", id)
	case "resume":
		err, msg = d.Resume(ctx, id), i18n.Sprintf("task %s is resumed", id)
	case "resolve":
		var t tui.Moon
		if t, _, err = d.Resolve(ctx, id, resolveWith); err == nil {
			msg = i18n.Sprintf("task %s resolves %s's conflict; approve it to merge both: moons tasks approve %s", t.Name(), id, t.Name())
		}
	}
	if err != nil {
		a.errorf(termtext.Clean(err.Error()))
		return ExitError
	}
	fmt.Fprintln(a.Stdout, termtext.Clean(msg))
	return ExitOK
}

func approvedText(id string, m tui.TaskMerge) string {
	msg := i18n.Sprintf("task %s is approved; it changed nothing, so nothing was merged", id)
	if m.Commit != "" {
		msg = i18n.Sprintf("task %s is merged into %s (%s); its worktree and branch are removed", id, m.Into, m.Commit[:min(7, len(m.Commit))])
	}
	if m.Note != "" {
		msg += "\n" + m.Note
	}
	return msg
}
