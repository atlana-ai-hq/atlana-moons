package cli

// US-33: `moons task-run` runs one delegated task on a worker host, for a
// moons on another machine that reaches it over ssh.

import (
	"context"
	"errors"
	"flag"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/localapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/taskrun"
)

// taskRun is `moons task-run`: the task spec on stdin, its events on
// stdout (protocol v9). It is what `ssh host moons task-run` starts.
func (a *App) taskRun(args []string) int {
	fs := flag.NewFlagSet("task-run", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		a.errorf(i18n.T("usage: moons task-run (started by moons over ssh; reads a task on stdin)"))
		return ExitInvalid
	}
	if a.Stdin == nil {
		a.errorf(i18n.T("task-run needs the task on stdin"))
		return ExitInvalid
	}
	ctx := a.ServeContext
	if ctx == nil {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
	}
	// When ssh goes away, the next line written would end this process at
	// once and leave the clone behind. With SIGPIPE caught, the write fails
	// instead, and Serve ends and cleans up. (Not signal.Ignore: the moon's
	// commands would inherit that.)
	pipe := make(chan os.Signal, 1)
	signal.Notify(pipe, syscall.SIGPIPE)
	defer signal.Stop(pipe)
	log, closeLog := a.logger()
	defer closeLog()
	if dir := a.runDir(); dir != "" { // the clone goes there; a fresh host has none yet
		if err := os.MkdirAll(dir, 0o700); err != nil {
			a.errorf(err.Error())
			return ExitError
		}
	}
	run := a.Env.Run
	if run == nil {
		run = SystemRunner
	}
	err := taskrun.Serve(ctx, a.Stdin, a.Stdout, taskrun.Config{
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return run(ctx, name, args...)
		},
		LookPath: a.lookPath(),
		TempDir:  a.runDir(),
		Template: func(root, name string) (task.Template, error) {
			b := *a
			b.Env.Cwd = root
			return b.remoteTemplate(name)
		},
	})
	if err != nil {
		log.Warn("task-run ended", "err", err.Error())
		return ExitError
	}
	return ExitOK
}

func (a *App) lookPath() func(string) (string, error) {
	if a.Env.LookPath != nil {
		return a.Env.LookPath
	}
	return exec.LookPath
}

// remoteTemplate is the moon name as this host has it: from the clone's
// .moons (the project's own moons, committed) or this host's global moons.
// It runs on this host's login. Nothing is approved for it: no one is here
// to answer, so a script, MCP server, endpoint or tool that would ask the
// user is refused.
func (a *App) remoteTemplate(name string) (task.Template, error) {
	if a.runDir() != "" {
		if err := os.MkdirAll(a.runDir(), 0o700); err != nil {
			return task.Template{}, err
		}
	}
	res, err := moonspec.Load(a.roots(filepath.Join(a.Env.Cwd, ".moons")))
	if err != nil {
		return task.Template{}, err
	}
	l, ok := res.Find(name)
	switch {
	case !ok:
		return task.Template{}, errors.New(i18n.Sprintf("there is no moon named %s on this host: commit it in the project's .moons or add it to this host's global moons", name))
	case !l.Valid:
		return task.Template{}, errors.New(i18n.Sprintf("%s has an invalid moon file (run `moons validate`)", name))
	case l.Moon.Auth != "subscription" && l.Moon.Auth != "local":
		return task.Template{}, errors.New(i18n.Sprintf("%s uses an API key; a remote task runs only on this host's own subscription CLI or a local model", name))
	}
	drivers := map[string]provider.Driver{}
	for _, d := range a.drivers() {
		drivers[d.Provider()+"/"+string(driverMode(d))] = d
	}
	deny := scripts.Approver(func(context.Context, scripts.Request) (bool, error) { return false, nil })
	log, _ := a.logger()
	build := func(root string, cfg moon.Config) (moon.Config, error) {
		d, ok := a.driverFor(drivers, l.Moon)
		if !ok {
			return cfg, errors.New(i18n.Sprintf("provider %s with auth %s isn't supported yet", l.Moon.Provider, l.Moon.Auth))
		}
		if ld, ok := d.(*localapi.Driver); ok {
			ld.Approve = a.endpointApprover(l.Moon.Name, deny)
		}
		d = a.withFallback(drivers, l.Moon, d, func(ld *localapi.Driver) { ld.Approve = a.endpointApprover(l.Moon.Name, deny) })
		gate := a.scriptGate(log, l, deny)
		gate.Runner.Root = root
		cfg.Driver, cfg.Scripts, cfg.MCP = d, gate, a.mcpGate(l, deny)
		return cfg, nil
	}
	return task.Template{Spec: l.Moon, Build: build}, nil
}
