package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/charmbracelet/x/term"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/ops"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
)

// op is `moons op list` and `moons op run`: known operations, run with no
// model (docs/adr/0001-deterministic-operations.md).
func (a *App) op(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "list":
			return a.opList(args[1:])
		case "run":
			return a.opRun(args[1:])
		}
	}
	a.errorf(i18n.T("usage: moons op list | moons op run <id> [--input json] [--allow cap,…] [--json]"))
	return ExitInvalid
}

// dispatcher has the project's operations. approve asks a person about a new
// or changed script; nil leaves it blocked.
func (a *App) dispatcher(log *slog.Logger, approve scripts.Approver) (*ops.Dispatcher, error) {
	list, err := ops.Builtin(ops.Deps{
		Load: func() (*moonspec.Result, error) { return moonspec.Load(a.roots("")) },
		Gate: func(l moonspec.Loaded) *scripts.Gate { return a.scriptGate(log, l, approve) },
		Paused: func(l moonspec.Loaded) bool {
			_, paused := store.New(a.stateDir(l)).Paused(l.Moon.Name)
			return paused
		},
	})
	if err != nil {
		return nil, err
	}
	d := &ops.Dispatcher{ProjectID: scripts.ProjectKey(a.Env.Cwd)}
	return d, d.Register(list...)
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
	id := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		id, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return ExitInvalid
	}
	if id == "" || fs.NArg() > 0 {
		a.errorf(i18n.T("usage: moons op list | moons op run <id> [--input json] [--allow cap,…] [--json]"))
		return ExitInvalid
	}
	req := ops.Request{Operation: id, Input: json.RawMessage(*input), Allow: []ops.Capability{ops.Read}}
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
	res := d.Run(ctx, req)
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
	if res.Truncated {
		fmt.Fprintln(a.Stdout, i18n.T("the output was cut"))
	}
	raw, _ := res.Output.(json.RawMessage)
	if len(raw) == 0 {
		return
	}
	var s ops.ScriptOutput
	if json.Unmarshal(raw, &s) == nil && s.Script != "" {
		fmt.Fprint(a.Stdout, termtext.Clean(s.Stdout))
		fmt.Fprint(a.Stderr, termtext.Clean(s.StderrTail))
		return
	}
	a.printJSON(raw)
}

// terminalApprover asks on the terminal, or is nil when there is none: then a
// new or changed script stays blocked. There is no flag that answers yes, so
// an agent running this command can't approve a script for itself.
func (a *App) terminalApprover() scripts.Approver {
	f, ok := a.Stdin.(*os.File)
	if !ok || !term.IsTerminal(f.Fd()) {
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
		fmt.Fprint(out, i18n.T("Approve it? Type yes or no: "))
		line, err := bufio.NewReader(in).ReadString('\n')
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err != nil && line == "" {
			return false, err
		}
		ans := strings.ToLower(strings.TrimSpace(line))
		return ans == "yes" || ans == "sim", nil
	}
}
