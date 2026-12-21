package cli

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// workflowCmd is `moons workflow` (deterministic-first US-4). list,
// validate and show read the files; the rest is a request to the running
// `moons serve`, which runs the workflows with the tasks.
func (a *App) workflowCmd(args []string) int {
	verb := "list"
	if len(args) > 0 {
		verb, args = args[0], args[1:]
	}
	switch verb {
	case "list":
		return a.workflowList()
	case "validate":
		return a.workflowValidate()
	case "show":
		if len(args) != 1 {
			break
		}
		r, err := a.workflowStore().Get(args[0])
		if err != nil {
			a.errorf(i18n.Sprintf("no run %s here", args[0]))
			return ExitError
		}
		fmt.Fprintln(a.Stdout, termtext.Clean(fmt.Sprintf("%s %s %s", r.ID, r.Workflow, r.Status)))
		for _, s := range r.Steps {
			line := fmt.Sprintf("  %s: %s", s.ID, s.Status)
			for _, x := range []string{s.TaskID, s.OpRun, s.Approval, s.Code, s.Note} {
				if x != "" {
					line += " " + x
				}
			}
			fmt.Fprintln(a.Stdout, termtext.Clean(line))
		}
		return ExitOK
	case "run", "status", "cancel", "resume", "approve", "reject":
		return a.workflowAction(verb, args)
	}
	a.errorf(i18n.T(workflowUsage))
	return ExitInvalid
}

func (a *App) workflowList() int {
	all, issues := moonspec.LoadWorkflows(a.Env.Cwd)
	names := make([]string, 0, len(all))
	for n := range all {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		fmt.Fprintln(a.Stdout, termtext.Clean(fmt.Sprintf("%s (%s)", n, i18n.Sprintf("%d steps", len(all[n].Steps)))))
	}
	for _, r := range a.workflowStore().List() {
		fmt.Fprintln(a.Stdout, termtext.Clean(fmt.Sprintf("%s %s %s %s", r.ID, r.Workflow, r.Status, r.UpdatedAt.Local().Format(time.DateTime))))
	}
	if len(names) == 0 {
		fmt.Fprintln(a.Stdout, i18n.T("no workflows: add one to .moons/workflows/<name>.yaml"))
	}
	if len(issues) > 0 {
		a.printIssues(issues)
		return ExitInvalid
	}
	return ExitOK
}

func (a *App) workflowValidate() int {
	all, issues := moonspec.LoadWorkflows(a.Env.Cwd)
	if len(issues) > 0 {
		a.printIssues(issues)
		return ExitInvalid
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("%d workflow(s) valid", len(all)))
	return ExitOK
}

func (a *App) printIssues(issues []moonspec.Issue) {
	for _, is := range issues {
		a.errorf(fmt.Sprintf("%s: %s %s", filepath.Base(is.File), is.Field, is.Message))
	}
}

// workflowAction sends one /workflow request to `moons serve`. A gate is a
// person's: approve takes a typed yes on a terminal, so an agent running
// this command can't answer one.
func (a *App) workflowAction(verb string, args []string) int {
	need := map[string]int{"run": 1, "status": 0, "cancel": 1, "resume": 1, "approve": 2, "reject": 3}[verb]
	if len(args) < need {
		a.errorf(i18n.T(workflowUsage))
		return ExitInvalid
	}
	if verb == "approve" {
		f := a.terminal()
		if f == nil {
			a.errorf(i18n.T("a workflow gate is approved by a person: run this on a terminal, or use /workflow approve in moons"))
			return ExitInvalid
		}
		yes, err := typedYes(f, a.Stderr, i18n.Sprintf("Approve step %s of %s? Type yes or no: ", args[1], args[0]))
		if err != nil || !yes {
			a.errorf(i18n.T("not approved"))
			return ExitError
		}
	}
	rem, code := a.dialServe("moons workflow", "workflow")
	if rem == nil {
		return code
	}
	defer rem.Close()
	w, ok := rem.Delegator().(tui.Workflower)
	if !ok {
		a.errorf(i18n.T("workflows aren't available in this session"))
		return ExitError
	}
	out, err := w.Workflow(context.Background(), "", append([]string{verb}, args...))
	if err != nil {
		a.errorf(termtext.Clean(err.Error()))
		return ExitError
	}
	fmt.Fprintln(a.Stdout, termtext.Clean(strings.TrimRight(out, "\n")))
	return ExitOK
}

// dialServe connects to the project's running `moons serve` as client; cmd
// is the chat command to use instead when none runs.
func (a *App) dialServe(client, cmd string) (*session.Remote, int) {
	rw, err := net.DialTimeout("unix", a.socketPath(), 2*time.Second)
	if err != nil {
		a.errorf(i18n.Sprintf("no moons serve is running for this project; open moons and use /%s there, or start moons serve", cmd))
		return nil, ExitError
	}
	host, _ := os.Hostname()
	rem, err := session.Dial(rw, client, host)
	if err != nil {
		rw.Close()
		a.errorf(termtext.Clean(err.Error()))
		return nil, ExitError
	}
	return rem, ExitOK
}
