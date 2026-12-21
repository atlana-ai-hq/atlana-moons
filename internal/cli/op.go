package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/charmbracelet/x/term"

	"github.com/atlana-ai-hq/atlana-moons/internal/evidence"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/ops"
	"github.com/atlana-ai-hq/atlana-moons/internal/plan"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
)

const opUsage = "usage: moons op list | moons op run <id> [--input json] [--allow cap,…] [--log file] [--reuse] [--json] | moons op enable|disable <pack>"

// op is `moons op`: known operations, run with no model
// (docs/adr/0001-deterministic-operations.md), and the packs of them a person
// turns on (docs/adr/0002-developer-packs.md).
func (a *App) op(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "list":
			return a.opList(args[1:])
		case "run":
			return a.opRun(args[1:])
		case "enable":
			return a.opEnable(args[1:])
		case "disable":
			return a.opDisable(args[1:])
		}
	}
	a.errorf(i18n.T(opUsage))
	return ExitInvalid
}

// dispatcher has the project's operations. approve asks a person about a new
// or changed script; nil leaves it blocked.
func (a *App) dispatcher(log *slog.Logger, approve scripts.Approver) (*ops.Dispatcher, error) {
	deps := a.opDeps(log, approve)
	list, err := ops.Builtin(deps)
	if err != nil {
		return nil, err
	}
	d := &ops.Dispatcher{ProjectID: scripts.ProjectKey(a.Env.Cwd), Runs: deps.Runs}
	return d, d.Register(list...)
}

func (a *App) opDeps(log *slog.Logger, approve scripts.Approver) ops.Deps {
	look, getenv := a.Env.LookPath, a.Env.Getenv
	if look == nil {
		look = func(string) (string, error) { return "", exec.ErrNotFound }
	}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	return ops.Deps{
		Root: a.Env.Cwd, LookPath: look, Getenv: getenv,
		Packs:   &scripts.UserApprovals{DataDir: a.Env.DataDir, Project: a.Env.Cwd, File: ops.PackLockFile},
		Runs:    &evidence.Store{Dir: filepath.Join(a.Env.Cwd, ".moons", "state"), Seal: &scripts.UserApprovals{DataDir: a.Env.DataDir, Project: a.Env.Cwd}},
		PlanDir: func() string { return plan.Find(a.Env.Cwd, getenv) },
		Task: func(id string) (ops.Task, error) {
			t, err := a.tasksDir().Load(id)
			if err != nil {
				return ops.Task{}, err
			}
			o := ops.Task{ID: t.ID, Moon: t.Moon, Status: string(t.Status), Branch: task.Branch(t.ID), Base: t.Base, Host: t.Host, Prompt: t.Prompt}
			if n := len(t.Commits); n > 0 {
				o.Last = t.Commits[n-1]
			}
			if t.Parent.Kind == "plan" {
				o.Stream = t.Parent.ID
			}
			return o, nil
		},
		Tree: func(ctx context.Context, id string) (string, string, bool, error) {
			t, ok, err := a.worktrees().TaskTree(ctx, id)
			return t.Dir, t.Base, ok, err
		},
		Load: func() (*moonspec.Result, error) { return moonspec.Load(a.roots("")) },
		Gate: func(l moonspec.Loaded) *scripts.Gate { return a.scriptGate(log, l, approve) },
		Paused: func(l moonspec.Loaded) bool {
			_, paused := store.New(a.stateDir(l)).Paused(l.Moon.Name)
			return paused
		},
	}
}

// opEnable turns a pack on for this project. Only a typed yes on a terminal
// does it: no flag, so an agent running the command can't.
func (a *App) opEnable(args []string) int {
	if len(args) != 1 || !slices.Contains(ops.Packs(), args[0]) {
		a.errorf(i18n.Sprintf("usage: moons op enable <pack>; the packs are: %s", strings.Join(ops.Packs(), ", ")))
		return ExitInvalid
	}
	f := a.terminal()
	if f == nil {
		a.errorf(i18n.T("a person has to turn a pack on: run this in a terminal"))
		return ExitInvalid
	}
	return a.enablePack(f, args[0])
}

func (a *App) enablePack(in io.Reader, id string) int {
	d := a.opDeps(slog.New(slog.DiscardHandler), nil)
	p, err := d.Pack(id)
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	if on, err := d.PackEnabled(p); err == nil && on {
		fmt.Fprintln(a.Stdout, i18n.Sprintf("pack %s is already on for this project", id))
		return ExitOK
	}
	fmt.Fprintln(a.Stderr, i18n.Sprintf("Turn on pack %s for %s? It runs %s with:", id, termtext.Clean(a.Env.Cwd), termtext.Clean(p.Program)))
	for _, c := range p.Commands {
		fmt.Fprintf(a.Stderr, "  %s\n", c)
	}
	fmt.Fprintln(a.Stderr, i18n.T("go test runs the code of this project and of its tasks, including code an agent has just written. It runs as you: it can read and change your files and use the network. moons asks again when the pack or your Go changes."))
	yes, err := typedYes(in, a.Stderr, i18n.T("Turn it on? Type yes or no: "))
	if err != nil || !yes {
		a.errorf(i18n.Sprintf("pack %s stays off", id))
		return ExitInvalid
	}
	if err := d.EnablePack(p); err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("pack %s is on for this project", id))
	return ExitOK
}

func (a *App) opDisable(args []string) int {
	if len(args) != 1 || !slices.Contains(ops.Packs(), args[0]) {
		a.errorf(i18n.Sprintf("usage: moons op disable <pack>; the packs are: %s", strings.Join(ops.Packs(), ", ")))
		return ExitInvalid
	}
	if err := a.opDeps(slog.New(slog.DiscardHandler), nil).DisablePack(args[0]); err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("pack %s is off for this project", args[0]))
	return ExitOK
}

func (a *App) opList(args []string) int {
	fs := flag.NewFlagSet("op list", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	asJSON := fs.Bool("json", false, i18n.T("print JSON"))
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return ExitInvalid
	}
	d, err := a.dispatcher(slog.New(slog.DiscardHandler), nil)
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	if *asJSON {
		a.printJSON(d.Definitions())
		return ExitOK
	}
	tw := tabwriter.NewWriter(a.Stdout, 0, 0, 2, ' ', 0)
	for _, def := range d.Definitions() {
		var in []string
		for _, f := range def.Input {
			in = append(in, f.Name)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", def.ID, strings.Join(in, ", "), i18n.T(def.Summary))
	}
	tw.Flush()
	return ExitOK
}

func (a *App) opRun(args []string) int {
	fs := flag.NewFlagSet("op run", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	asJSON := fs.Bool("json", false, i18n.T("print JSON"))
	input := fs.String("input", "{}", i18n.T("the operation's input, a JSON object"))
	allow := fs.String("allow", "", i18n.T("what it may do besides read: test, build, write, network"))
	logFile := fs.String("log", "", i18n.T("write the tool's raw output to this new file"))
	reuse := fs.Bool("reuse", false, i18n.T("take an earlier result when nothing it depends on changed (git.summary and git.diff only)"))
	id := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		id, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return ExitInvalid
	}
	if id == "" || fs.NArg() > 0 {
		a.errorf(i18n.T(opUsage))
		return ExitInvalid
	}
	req := ops.Request{Operation: id, Input: json.RawMessage(*input), Allow: []ops.Capability{ops.Read}, Reuse: *reuse}
	for _, c := range strings.Split(*allow, ",") {
		if c = strings.TrimSpace(c); c == "" {
			continue
		}
		if !ops.ValidCapability(ops.Capability(c)) {
			a.errorf(i18n.Sprintf("unknown capability %q", c))
			return ExitInvalid
		}
		req.Allow = append(req.Allow, ops.Capability(c))
	}
	log, closeLog := a.logger()
	defer closeLog()
	d, err := a.dispatcher(log, a.terminalApprover())
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var out *os.File
	if *logFile != "" { // before the run, so a bad name costs nothing
		if out, err = os.OpenFile(*logFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err != nil {
			a.errorf(err.Error())
			return ExitInvalid
		}
		defer out.Close()
	}
	res := d.Run(ctx, req)
	if out != nil {
		if res.Log == nil {
			a.errorf(i18n.T("the operation made no raw output, so the log file is empty"))
		} else if _, err := io.WriteString(out, res.Log.Text); err != nil {
			a.errorf(err.Error())
		}
	}
	if *asJSON {
		a.printJSON(res)
	} else {
		a.printOp(res)
	}
	switch {
	case res.Status == ops.Success:
		return ExitOK
	case !res.Status.Ran():
		return ExitInvalid
	}
	return ExitError
}

func (a *App) printOp(res ops.Result) {
	fmt.Fprintf(a.Stdout, "%s: %s (%d ms)\n", termtext.Clean(res.Operation), res.Status, res.DurationMS)
	if res.Error != nil {
		fmt.Fprintf(a.Stdout, "%s: %s\n", res.Error.Code, termtext.Clean(res.Error.Message))
	}
	if r := res.Reuse; r != nil {
		if r.Hit {
			fmt.Fprintln(a.Stdout, i18n.Sprintf("reused the result of %s", r.From))
		} else if r.Why != "" {
			fmt.Fprintln(a.Stdout, i18n.Sprintf("not reused: %s", termtext.Clean(r.Why)))
		}
	}
	switch {
	case len(res.Artifacts) > 0:
		fmt.Fprintln(a.Stdout, i18n.Sprintf("saved as %s", res.RunID))
	case res.NotSaved != "":
		a.errorf(i18n.Sprintf("this run wasn't saved: %s", termtext.Clean(res.NotSaved)))
	}
	if c := res.Counts; c != nil {
		fmt.Fprintln(a.Stdout, i18n.Sprintf("tests: %d passed, %d failed, %d skipped, %d unfinished", c.Passed, c.Failed, c.Skipped, c.Unfinished))
	}
	for _, g := range res.Diagnostics {
		at := strings.TrimSpace(g.Package + " " + g.Test)
		if g.File != "" {
			at = strings.TrimSpace(at + " " + fmt.Sprintf("%s:%d", g.File, g.Line))
		}
		fmt.Fprintf(a.Stdout, "- %s: %s\n", termtext.Clean(at), strings.ReplaceAll(termtext.Clean(g.Message), "\n", "\n  "))
	}
	if res.Truncated {
		fmt.Fprintln(a.Stdout, i18n.T("the output was cut"))
	}
	raw, _ := res.Output.(json.RawMessage)
	if len(raw) == 0 {
		return
	}
	var page ops.ReadOutput
	if res.Operation == "run.read" && json.Unmarshal(raw, &page) == nil {
		fmt.Fprint(a.Stdout, termtext.Clean(page.Text))
		if page.NextOffset != 0 {
			fmt.Fprintln(a.Stdout, "\n"+i18n.Sprintf("more: --input '{\"run\":\"%s\",\"log\":%v,\"offset\":%d}'", page.Run, page.Log, page.NextOffset))
		}
		return
	}
	var s ops.ScriptOutput
	if json.Unmarshal(raw, &s) == nil && s.Script != "" {
		fmt.Fprint(a.Stdout, termtext.Clean(s.Stdout))
		fmt.Fprint(a.Stderr, termtext.Clean(s.StderrTail))
		return
	}
	var b bytes.Buffer
	if json.Indent(&b, raw, "", "  ") == nil {
		fmt.Fprintln(a.Stdout, termtext.Clean(b.String()))
	}
}

// terminal is the terminal a person types on, or nil.
func (a *App) terminal() *os.File {
	if f, ok := a.Stdin.(*os.File); ok && term.IsTerminal(f.Fd()) {
		return f
	}
	return nil
}

// terminalApprover asks on the terminal, or is nil when there is none: then a
// new or changed script stays blocked. There is no flag that answers yes, so
// an agent running this command can't approve a script for itself.
func (a *App) terminalApprover() scripts.Approver {
	f := a.terminal()
	if f == nil {
		return nil
	}
	return askOn(f, a.Stderr)
}

// askOn asks about a script and takes only a typed yes.
func askOn(in io.Reader, out io.Writer) scripts.Approver {
	return func(ctx context.Context, r scripts.Request) (bool, error) {
		if r.Changed {
			fmt.Fprintln(out, i18n.Sprintf("%s wants to run script %s, which changed since you approved it:", r.Moon, r.Script.Name))
		} else {
			fmt.Fprintln(out, i18n.Sprintf("%s wants to run a new script, %s:", r.Moon, r.Script.Name))
		}
		fmt.Fprintf(out, "  %s\n", termtext.Clean(r.Script.Run))
		yes, err := typedYes(in, out, i18n.T("Approve it? Type yes or no: "))
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return yes, err
	}
}

// typedYes takes only the whole word.
func typedYes(in io.Reader, out io.Writer, question string) (bool, error) {
	fmt.Fprint(out, question)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		return false, err
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "yes" || ans == "sim", nil
}
