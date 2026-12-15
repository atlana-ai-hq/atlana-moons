package cli

import (
	"flag"
	"fmt"
	"net"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/usage"
)

// tasksCmd is `moons tasks` (US-48): list, show, log and prune read
// .moons/state/tasks from disk; the actions go through a running
// `moons serve`.
func (a *App) tasksCmd(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "show":
			return a.taskShow(args[1:])
		case "log":
			return a.taskLog(args[1:])
		case "prune":
			return a.tasksPrune(args[1:])
		case "approve", "reject", "cancel", "discard", "resume", "resolve":
			return a.taskAction(args[0], args[1:])
		}
		if !strings.HasPrefix(args[0], "-") {
			a.tasksUsage()
			return ExitInvalid
		}
	}
	fs := flag.NewFlagSet("tasks", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	all := fs.Bool("all", false, i18n.T("also list approved, cancelled and failed tasks"))
	asJSON := fs.Bool("json", false, i18n.T("print JSON"))
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		a.tasksUsage()
		return ExitInvalid
	}
	list := []task.Task{}
	for _, t := range a.tasksDir().List() {
		if *all || !t.Ended() {
			list = append(list, t)
		}
	}
	if *asJSON {
		return a.tasksJSON(list)
	}
	if len(list) == 0 {
		fmt.Fprintln(a.Stdout, i18n.T("no tasks"))
		return ExitOK
	}
	w := tabwriter.NewWriter(a.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, i18n.T("ID\tMOON\tSTATUS\tBRANCH\tAGE\tFROM"))
	now := a.now()
	for _, t := range list {
		st := string(t.Status)
		if t.Host != "" { // US-33
			st = i18n.Sprintf("%s on %s", st, t.Host)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", t.ID, t.Moon, st, t.Branch, age(now.Sub(t.CreatedAt)), parentText(t.Parent))
	}
	w.Flush()
	return ExitOK
}

func (a *App) tasksUsage() {
	a.errorf(i18n.T("usage: moons tasks [--all] [--json] | show <id> [--json] | log <id> | prune [--older-than 30d] [--dry-run] | approve <id> [note] | reject <id> <text> | cancel <id> | discard <id> | resume <id> | resolve <id> [@moon]"))
}

func (a *App) now() time.Time { return time.Now() }

func (a *App) tasksJSON(v any) int {
	a.printJSON(v)
	return ExitOK
}

// age is a short duration: 45s, 12m, 3h, 2d.
func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func parentText(p task.Parent) string {
	switch {
	case p.Kind == "goal" && p.Chat != "": // its orchestrator (US-52)
		return i18n.Sprintf("goal %s (%s)", p.ID, p.Chat)
	case p.Kind == "goal":
		return i18n.Sprintf("goal %s", p.ID)
	case p.Chat != "":
		return p.Chat
	}
	return p.Kind
}

// oneTask loads the task named by the only argument.
func (a *App) oneTask(name string, args []string) (task.Task, int) {
	if len(args) != 1 {
		a.errorf(i18n.Sprintf("usage: moons tasks %s <id>", name))
		return task.Task{}, ExitInvalid
	}
	t, err := a.tasksDir().Load(args[0])
	if err != nil {
		a.errorf(err.Error())
		return t, ExitError
	}
	return t, ExitOK
}

func (a *App) taskShow(args []string) int {
	asJSON := len(args) > 0 && args[len(args)-1] == "--json"
	if asJSON {
		args = args[:len(args)-1]
	}
	t, code := a.oneTask("show", args)
	if code != ExitOK {
		return code
	}
	if asJSON {
		return a.tasksJSON(t)
	}
	p := func(k, v string) { fmt.Fprintf(a.Stdout, "%-9s %s\n", k+":", v) }
	p(i18n.T("task"), t.ID)
	p(i18n.T("moon"), t.Moon)
	p(i18n.T("status"), string(t.Status))
	p(i18n.T("branch"), t.Branch)
	p(i18n.T("from"), parentText(t.Parent))
	if g, err := a.goalsDir().Get(t.Parent.ID); t.Parent.Kind == "goal" && err == nil {
		p(i18n.T("goal"), goalTokens(g))
	}
	p(i18n.T("started"), t.CreatedAt.Local().Format("2006-01-02 15:04"))
	p(i18n.T("commits"), fmt.Sprint(len(t.Commits)))
	fmt.Fprintln(a.Stdout, "\n"+i18n.T("Prompt:"))
	fmt.Fprintln(a.Stdout, t.Prompt)
	if t.Report != "" {
		fmt.Fprintln(a.Stdout, "\n"+i18n.T("Report:"))
		fmt.Fprintln(a.Stdout, t.Report)
	}
	return ExitOK
}

// goalTokens is a goal's tokens so far and its budget (US-49).
func goalTokens(g goal.Goal) string {
	used := goal.FormatTokens(g.Used())
	switch {
	case g.StopReason == goal.StopBudget:
		return i18n.Sprintf("%s: %s of %s tokens; stopped at its budget", g.ID, used, goal.FormatTokens(g.Budget))
	case g.Budget > 0:
		return i18n.Sprintf("%s: %s of %s tokens", g.ID, used, goal.FormatTokens(g.Budget))
	}
	return i18n.Sprintf("%s: %s tokens, no budget", g.ID, used)
}

func (a *App) taskLog(args []string) int {
	t, code := a.oneTask("log", args)
	if code != ExitOK {
		return code
	}
	recs, err := a.tasksDir().Moon(t.ID).Log(t.Moon)
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	for _, r := range recs {
		fmt.Fprintf(a.Stdout, "[%s] %s\n%s\n\n", r.TS.Local().Format("15:04:05"), r.Role, strings.TrimSpace(r.Text))
	}
	return ExitOK
}

// serving says whether a `moons serve` answers on the project's socket.
func (a *App) serving() bool {
	c, err := net.DialTimeout("unix", a.socketPath(), time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func (a *App) tasksPrune(args []string) int {
	fs := flag.NewFlagSet("tasks prune", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	older := fs.String("older-than", "30d", i18n.T("only tasks that ended before this (30d, 12h, or a date)"))
	dry := fs.Bool("dry-run", false, i18n.T("only show what would be removed"))
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		a.tasksUsage()
		return ExitInvalid
	}
	before, ok := usage.ParseSince(*older, a.now())
	if !ok {
		a.errorf(i18n.Sprintf("--older-than must be a duration like 30d or 12h, or a date like 2026-11-30, not %q", *older))
		return ExitInvalid
	}
	if !*dry && a.serving() {
		a.errorf(i18n.T("moons serve is running for this project; stop it before pruning, or use --dry-run"))
		return ExitError
	}
	n := 0
	for _, t := range a.tasksDir().List() {
		if !t.Ended() || !t.UpdatedAt.Before(before) {
			continue
		}
		n++
		if *dry {
			fmt.Fprintln(a.Stdout, i18n.Sprintf("would remove %s (%s, %s)", t.ID, t.Moon, t.Status))
			continue
		}
		if err := a.tasksDir().Remove(t.ID); err != nil {
			a.errorf(err.Error())
			return ExitError
		}
		fmt.Fprintln(a.Stdout, i18n.Sprintf("removed %s (%s, %s)", t.ID, t.Moon, t.Status))
	}
	if n == 0 {
		fmt.Fprintln(a.Stdout, i18n.T("nothing to prune"))
	}
	return ExitOK
}
