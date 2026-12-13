package cli

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/localapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// CodeUnknownMoon is /delegate naming no moon.
const CodeUnknownMoon = "unknown_moon"

// tasksDir is where the project's tasks live (US-38).
func (a *App) tasksDir() task.Store {
	return task.Store{Dir: filepath.Join(a.Env.Cwd, ".moons", "state")}
}

// appTasks starts delegated tasks for the TUI (US-38).
type appTasks struct {
	a         *App
	log       *slog.Logger
	sup       *task.Supervisor
	drivers   map[string]provider.Driver
	approvals *tui.ScriptApprovals
}

func (a *App) newTasks(log *slog.Logger, drivers map[string]provider.Driver, approvals *tui.ScriptApprovals, alerts string) *appTasks {
	sup := task.NewSupervisor(task.Config{Store: a.tasksDir(), Trees: a.worktrees(), Alerts: alerts})
	return &appTasks{a: a, log: log, sup: sup, drivers: drivers, approvals: approvals}
}

// Delegate starts a task of the moon named name, as its file is now.
func (t *appTasks) Delegate(ctx context.Context, name, prompt string) (tui.Moon, string, error) {
	res, err := moonspec.Load(t.a.roots(""))
	if err != nil {
		return nil, "", err
	}
	var l moonspec.Loaded
	for _, m := range res.Moons {
		if m.Moon.Name == name {
			l = m
		}
	}
	switch {
	case l.Moon.Name == "":
		return nil, "", errors.New(CodeUnknownMoon + ": " + i18n.Sprintf("there is no moon named %s", name))
	case !l.Valid:
		return nil, "", errors.New(i18n.Sprintf("%s has an invalid moon file (run `moons validate`)", name))
	}
	run, err := t.sup.Start(ctx, task.Template{Spec: l.Moon, Build: t.build(l)}, prompt, task.User)
	if err != nil {
		return nil, "", err
	}
	return run, accessNote(l.Moon), nil
}

// build gives a task's moon the template's driver and gates, with its
// scripts running in the task's worktree.
func (t *appTasks) build(l moonspec.Loaded) func(string, moon.Config) (moon.Config, error) {
	return func(root string, cfg moon.Config) (moon.Config, error) {
		a := t.a
		d, ok := a.driverFor(t.drivers, l.Moon)
		if !ok {
			return cfg, errors.New(i18n.Sprintf("provider %s with auth %s isn't supported yet", l.Moon.Provider, l.Moon.Auth))
		}
		if ld, ok := d.(*localapi.Driver); ok {
			ld.Approve = a.endpointApprover(l.Moon.Name, t.approvals.Approve)
		}
		d = a.withFallback(t.drivers, l.Moon, d, func(ld *localapi.Driver) {
			ld.Approve = a.endpointApprover(l.Moon.Name, t.approvals.Approve)
		})
		gate := a.scriptGate(t.log, l, t.approvals.Approve)
		gate.Runner.Root = root
		cfg.Driver, cfg.Scripts, cfg.MCP = d, gate, a.mcpGate(l, t.approvals.Approve)
		return cfg, nil
	}
}

// accessNote says why a task of spec can't change files; "" when it can.
func accessNote(spec moonspec.Moon) string {
	switch {
	case task.ChangesFiles(spec):
		return ""
	case spec.Access == provider.AccessAsk || spec.Access == provider.AccessWrite:
		return i18n.Sprintf("%s is a %s, so this task only reads files and reports what it found", spec.Name, spec.EffectiveRole())
	case spec.Access == "":
		return i18n.Sprintf("%s has no access set, so this task can't change files; set `access: ask` or `access: write` in its moon.yaml to let it", spec.Name)
	}
	return i18n.Sprintf("%s has `access: %s`, so this task only reads files and reports what it found", spec.Name, spec.Access)
}
