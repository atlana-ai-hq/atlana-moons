package cli

// moons ops-mcp (deterministic-first US-5): moons' read-only operations as
// MCP tools for a moon's model, with moons.yaml `ops: {mcp: true}`. The
// model's CLI starts `moons ops-mcp --socket <path>`; each call goes to the
// app over a private socket and runs through the dispatcher, with read as
// the only allowed capability (internal/opsmcp).

import (
	"context"
	"flag"
	"log/slog"
	"os"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/ops"
	"github.com/atlana-ai-hq/atlana-moons/internal/opsmcp"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

// opsCommand is how a model's CLI starts the ops MCP server: this same
// binary. nil when the path is unknown.
var opsCommand = func() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	return []string{exe, "ops-mcp"}
}

// opsTools is the set of tools a build of moons offers: the same in the
// app and in `moons ops-mcp`, which is the same binary.
func opsTools() (opsmcp.Set, error) {
	list, err := ops.Builtin(ops.Deps{})
	if err != nil {
		return opsmcp.Set{}, err
	}
	d := &ops.Dispatcher{}
	if err := d.Register(list...); err != nil {
		return opsmcp.Set{}, err
	}
	return opsmcp.Tools(d.Definitions()), nil
}

// opsMCP runs `moons ops-mcp --socket <path>`. It is internal: the model's
// CLI starts it.
func (a *App) opsMCP(args []string) int {
	fs := flag.NewFlagSet("ops-mcp", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	socket := fs.String("socket", "", "")
	if fs.Parse(args) != nil || *socket == "" {
		a.errorf(i18n.T("ops-mcp needs --socket"))
		return ExitError
	}
	set, err := opsTools()
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	known := func(name string) bool { _, ok := set.Op(name); return ok }
	call := func(r orchmcp.Request) orchmcp.Result { return orchmcp.Forward(*socket, r) }
	if err := orchmcp.ServeTools(a.Stdin, a.Stdout, "moons-ops", set.List(), known, call); err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	return ExitOK
}

// opsServer answers the ops tool calls of a session's moons.
type opsServer struct {
	ln  *orchmcp.Listener
	set opsmcp.Set
}

// newOpsServer starts the ops server when moons.yaml turns it on; nil
// otherwise, or when it can't start (logged).
func (a *App) newOpsServer(log *slog.Logger, settings moonspec.Settings) *opsServer {
	if !settings.Ops.MCPOn() {
		return nil
	}
	set, err := opsTools()
	if err == nil {
		var d *ops.Dispatcher
		// No one to ask: an operation that would ask a person isn't offered.
		if d, err = a.dispatcher(log, func(context.Context, scripts.Request) (bool, error) { return false, nil }); err == nil {
			var ln *orchmcp.Listener
			if ln, err = orchmcp.Listen("", opsmcp.Handle(d, set)); err == nil {
				return &opsServer{ln: ln, set: set}
			}
		}
	}
	log.Warn("ops tools are off", "err", err.Error())
	return nil
}

// tools are what a moon's turn gets from the ops server; nil without one.
// task is the task the moon works on, or "" for a chat: the operations run
// from the project, so a task's moon is told how to look at its own work.
func (s *opsServer) tools(task string) func(string) moon.Tools {
	if s == nil {
		return nil
	}
	brief := opsmcp.Brief + opsmcp.TaskBrief(task)
	return func(string) moon.Tools {
		return moon.Tools{Servers: opsmcp.Servers(opsCommand(), s.ln.Socket()), Allowed: s.set.Allowed(), System: brief}
	}
}

func (s *opsServer) close() {
	if s != nil {
		_ = s.ln.Close()
	}
}

// joinTools gives a turn the tools of both a and b; either may be nil.
func joinTools(a, b func(string) moon.Tools) func(string) moon.Tools {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	return func(input string) moon.Tools {
		x, y := a(input), b(input)
		return moon.Tools{Servers: append(x.Servers, y.Servers...), Allowed: append(x.Allowed, y.Allowed...), System: x.System + y.System}
	}
}
