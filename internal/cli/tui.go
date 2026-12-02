package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// stateDir is where the app writes moon logs and state for a moon: the
// project's .moons/state for project moons, the data dir for the others.
func (a *App) stateDir(l moonspec.Loaded) string {
	if l.Source == moonspec.SourceProject {
		return filepath.Join(a.Env.Cwd, ".moons", "state")
	}
	return a.Env.DataDir
}

// logger writes JSON logs to <StateDir>/moons.log, never to the terminal.
func (a *App) logger() (*slog.Logger, func()) {
	if a.Env.LogDir == "" {
		return slog.New(slog.DiscardHandler), func() {}
	}
	if err := os.MkdirAll(a.Env.LogDir, 0o700); err != nil {
		return slog.New(slog.DiscardHandler), func() {}
	}
	f, err := os.OpenFile(filepath.Join(a.Env.LogDir, "moons.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return slog.New(slog.DiscardHandler), func() {}
	}
	return slog.New(slog.NewJSONHandler(f, nil)), func() { f.Close() }
}

// runTUI opens the terminal app with every valid moon whose provider has a driver.
func (a *App) runTUI() (code int) {
	log, closeLog := a.logger()
	defer closeLog()
	res, ok := a.load(a.roots(""))
	if !ok {
		return ExitError
	}
	for _, is := range res.Issues {
		log.Warn("invalid moon file", "issue", is.String())
	}
	drivers := map[string]provider.Driver{}
	for _, d := range a.drivers() {
		drivers[d.Provider()] = d
	}
	var moons []tui.Moon
	approvals := tui.NewScriptApprovals()
	for _, l := range res.Moons {
		if !l.Valid {
			fmt.Fprintln(a.Stderr, i18n.Sprintf("skipping %s: invalid moon file (run `moons validate`)", l.Moon.Name))
			continue
		}
		d, ok := drivers[l.Moon.Provider]
		if !ok {
			fmt.Fprintln(a.Stderr, i18n.Sprintf("skipping %s: provider %s isn't supported yet", l.Moon.Name, l.Moon.Provider))
			continue
		}
		st := store.New(a.stateDir(l))
		gate := &scripts.Gate{
			Moon: l.Moon.Name, Scripts: l.Moon.Scripts, Approvals: st, Approve: approvals.Approve,
			Runner: scripts.Runner{Root: a.Env.Cwd, MoonDir: l.Dir},
		}
		m, err := moon.New(moon.Config{Spec: l.Moon, Driver: d, Store: st, Scripts: gate})
		if err != nil {
			fmt.Fprintln(a.Stderr, i18n.Sprintf("skipping %s: %v", l.Moon.Name, err))
			continue
		}
		moons = append(moons, m)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	model := tui.New(moons, tui.WithContext(ctx), tui.WithScriptApprovals(approvals))
	defer func() {
		// A panic outside Bubble Tea's own handler: Bubble Tea has already
		// restored the terminal by the time Run returns or unwinds.
		if r := recover(); r != nil {
			log.Error("panic", "value", fmt.Sprint(r), "stack", string(debug.Stack()))
			fmt.Fprintln(a.Stderr, i18n.Sprintf("moons crashed: %v (details in the log)", r))
			code = ExitError
		}
	}()
	run := a.RunProgram
	if run == nil {
		run = func(m tea.Model) error {
			_, err := tea.NewProgram(m).Run()
			return err
		}
	}
	if err := run(model); err != nil {
		log.Error("tui", "err", err.Error())
		if errors.Is(err, tea.ErrProgramPanic) {
			fmt.Fprintln(a.Stderr, i18n.T("moons crashed (details in the log)"))
		} else {
			a.errorf(err.Error())
		}
		return ExitError
	}
	return ExitOK
}
