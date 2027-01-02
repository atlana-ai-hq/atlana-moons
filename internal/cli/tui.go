package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/localapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/usage"
)

// stateDir is where the app writes moon logs and state for a moon: the
// project's .moons/state for project moons, the data dir for the others.
func (a *App) stateDir(l moonspec.Loaded) string {
	if l.Source == moonspec.SourceProject {
		return filepath.Join(a.Env.Cwd, ".moons", "state")
	}
	return a.Env.DataDir
}

// scriptApprovals is where a moon's script approvals live: in the user's
// data dir, never in the project tree (US-19). A scripts.lock.json left in
// the project's state dir is ignored, with one warning.
func (a *App) scriptApprovals(log *slog.Logger, l moonspec.Loaded) *scripts.UserApprovals {
	old := filepath.Join(a.stateDir(l), "moons", l.Moon.Name, scripts.LockFile)
	if _, err := os.Lstat(old); err == nil {
		log.Warn("ignoring script approvals stored in the project; scripts will ask again", "moon", l.Moon.Name, "file", old)
	}
	return &scripts.UserApprovals{DataDir: a.Env.DataDir, Project: a.Env.Cwd}
}

// scriptGate builds the gate that runs a moon's scripts (TUI and serve).
func (a *App) scriptGate(log *slog.Logger, l moonspec.Loaded, approve scripts.Approver) *scripts.Gate {
	return &scripts.Gate{
		Moon: l.Moon.Name, Scripts: l.Moon.Scripts, Approvals: a.scriptApprovals(log, l), Approve: approve,
		Runner:   scripts.Runner{Root: a.Env.Cwd, MoonDir: l.Dir, Getenv: a.Env.Getenv},
		StateDir: a.stateDir(l),
	}
}

// mcpGate builds the gate that decides which of a moon's MCP servers may
// start (US-19). Its approvals live beside the script approvals, in the
// user's data dir, and are asked through the same approver.
func (a *App) mcpGate(l moonspec.Loaded, approve scripts.Approver) *scripts.MCPGate {
	return &scripts.MCPGate{
		Moon: l.Moon.Name, MoonDir: l.Dir, Approve: approve,
		Approvals: &scripts.UserApprovals{DataDir: a.Env.DataDir, Project: a.Env.Cwd, File: scripts.MCPLockFile},
	}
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
	return slog.New(slog.NewJSONHandler(f, auth.LogOptions())), func() { f.Close() }
}

// driverMode is how a driver reaches its provider: drivers that report no
// mode are subscription (CLI) drivers.
func driverMode(d provider.Driver) provider.Mode {
	if m, ok := d.(interface{ Mode() provider.Mode }); ok {
		return m.Mode()
	}
	return provider.ModeSubscription
}

// localSession wires every valid moon whose provider has a driver, the
// channels and the groups in this process (US-16: what the TUI and
// `moons serve` run on).
func (a *App) localSession(log *slog.Logger) (*session.Local, bool) {
	res, ok := a.load(a.roots(""))
	if !ok {
		return nil, false
	}
	for _, is := range res.Issues {
		log.Warn("invalid moon file", "issue", is.String())
	}
	a.ledger = a.openLedger(res.Settings) // every call goes through it (deterministic-first US-4)
	drivers := map[string]provider.Driver{}
	for _, d := range a.drivers() {
		drivers[d.Provider()+"/"+string(driverMode(d))] = d
	}
	// Channels: membership from the moon files; the summary refresh runs on
	// the reading moon's driver (with defaults.summary_model when set).
	var specs []moonspec.Moon
	busDir := a.Env.DataDir
	for _, l := range res.Moons {
		if _, ok := a.driverFor(drivers, l.Moon); l.Valid && ok {
			specs = append(specs, l.Moon)
			if l.Source == moonspec.SourceProject {
				busDir = a.stateDir(l)
			}
		}
	}
	summaryModel := res.Settings.Defaults.SummaryModel
	channels, err := bus.New(bus.Config{
		Store: store.New(busDir), Channels: res.Settings.Channels, Moons: specs,
		MaxProposalsPerHour: res.Settings.Groups.MaxProposalsPerHour,
		Summarize: bus.DriverSummarizer(func(name string) (provider.Driver, string, bool) {
			for _, s := range specs {
				if s.Name == name {
					model := summaryModel
					if model == "" {
						model = s.Model
					}
					d, _ := a.driverFor(drivers, s)
					return a.guard(d, nil), model, true
				}
			}
			return nil, "", false
		}),
	})
	if err != nil {
		a.errorf(err.Error())
		return nil, false
	}
	var moons []tui.Moon
	members := map[string]group.Member{}
	approvals := tui.NewScriptApprovals()
	queue := approve.New(a.tasksDir().Dir, nil) // the run's approval queue (US-40)
	queue.SetAuto(a.autoApprove)
	alerts, _ := a.alertsDir(res.Moons)
	goals := a.newGoals(log, res, queue) // the orchestrator (US-42)
	roles := &appRoles{a: a, stores: map[string]*store.Store{}, alerts: alerts}
	for _, l := range res.Moons {
		if !l.Valid {
			fmt.Fprintln(a.Stderr, i18n.Sprintf("skipping %s: invalid moon file (run `moons validate`)", l.Moon.Name))
			continue
		}
		d, ok := a.driverFor(drivers, l.Moon)
		if !ok {
			goals.started(l.Moon.Name, nil, i18n.Errorf("provider %s with auth %s isn't supported yet", l.Moon.Provider, l.Moon.Auth))
			fmt.Fprintln(a.Stderr, i18n.Sprintf("skipping %s: provider %s with auth %s isn't supported yet", l.Moon.Name, l.Moon.Provider, l.Moon.Auth))
			continue
		}
		if ld, ok := d.(*localapi.Driver); ok {
			ld.Approve = a.endpointApprover(l.Moon.Name, approvals.Approve)
		}
		d = a.guard(a.withFallback(drivers, l.Moon, d, func(ld *localapi.Driver) {
			ld.Approve = a.endpointApprover(l.Moon.Name, approvals.Approve)
		}), nil)
		st := store.New(a.stateDir(l))
		gate := a.scriptGate(log, l, approvals.Approve)
		watchedBy := alerts
		if isWatcher(l) { // a watcher doesn't watch itself
			watchedBy = ""
		}
		m, err := moon.New(moon.Config{
			Alerts: watchedBy,
			Spec:   l.Moon, Driver: d, Store: st, Scripts: gate, MCP: a.mcpGate(l, approvals.Approve),
			Context: channels.Context, AfterTurn: channels.AfterTurn, AutoAllow: autoAllow(queue, ""), Tools: goals.tools(l.Moon.Name),
			Worktree: func(ctx context.Context) (moon.Worktree, error) {
				t, ok, err := a.worktrees().Active(ctx, l.Moon.Name)
				if !ok || err != nil {
					return moon.Worktree{}, err
				}
				return moon.Worktree{Dir: t.Dir, Branch: t.Branch, Brief: a.brief(log, t.StreamID)}, nil
			},
		})
		goals.started(l.Moon.Name, m, err)
		if err != nil {
			fmt.Fprintln(a.Stderr, i18n.Sprintf("skipping %s: %v", l.Moon.Name, err))
			continue
		}
		moons = append(moons, m)
		roles.stores[l.Moon.Name] = st
		members[l.Moon.Name] = group.DriverMember{Spec: l.Moon, Driver: d, System: moon.SystemPrompt(l.Moon), Budget: m}
	}
	// Groups live next to the channels; ones left open by the last run come
	// back paused.
	groups := &group.Manager{Dir: busDir, Members: func(name string) (group.Member, bool) {
		mb, ok := members[name]
		return mb, ok
	}}
	// US-9: when a group closes, its first member's provider writes the
	// decision summary, posted to the group's channel.
	groups.Summarize = group.DriverSummarizer(func(info group.Info) (group.DriverMember, bool) {
		if len(info.Members) == 0 {
			return group.DriverMember{}, false
		}
		mb, ok := members[info.Members[0]].(group.DriverMember)
		return mb, ok
	}, summaryModel)
	groups.Post = func(ch, id, text string) error {
		return channels.Post(ch, bus.ChannelMsg{From: bus.Group, Kind: bus.KindGroupDecision, GroupID: id, Text: text})
	}
	if err := groups.Load(); err != nil {
		log.Warn("groups", "err", err.Error())
	}
	limits := group.Limits{MaxTurns: res.Settings.Defaults.Group.MaxTurns, MaxTokens: res.Settings.Defaults.Group.MaxTokens}

	tasks := a.newTasks(log, drivers, approvals, alerts, queue, goals)
	goals.restore()
	return &session.Local{
		MoonList: moons, Bus: channels, Roles: roles, GroupManager: groups, GroupLimits: limits, ScriptAsk: approvals,
		Report: func(by usage.By) ([]usage.Row, error) { return usage.Report(a.usageDirs(), by, time.Time{}) },
		Tasks:  tasks, Goals: goals, AutoApprove: a.autoApprove, Overview: (&overviewReader{a: a, roles: roles}).read,
		Stop: shutdown(log, moons, tasks, goals, groups),
	}, true
}

func (a *App) uiFlag(fs *flag.FlagSet) *string {
	return fs.String("ui", "", i18n.T("the view to open: classic or mission"))
}

// setUI keeps --ui's value; "" leaves the one given before the command.
func (a *App) setUI(name string) bool {
	switch name {
	case "":
	case tui.UIClassic, tui.UIMission:
		a.ui = name
	default:
		a.errorf(i18n.Sprintf("unknown view %q (use classic or mission)", name))
		return false
	}
	return true
}

// asciiOnly reports whether the terminal's locale says it isn't UTF-8. With no
// locale set, UTF-8 is assumed, as the classic view does.
func (a *App) asciiOnly() bool {
	if a.Env.Getenv == nil {
		return false
	}
	for _, k := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := strings.ToLower(a.Env.Getenv(k)); v != "" {
			return !strings.Contains(v, "utf-8") && !strings.Contains(v, "utf8")
		}
	}
	return false
}

// runTUI opens the terminal app on a local session.
func (a *App) runTUI() (code int) {
	log, closeLog := a.logger()
	defer closeLog()
	release, ok := a.shareRepository(log)
	if !ok {
		return ExitError
	}
	defer release()
	sess, ok := a.localSession(log)
	if !ok {
		return ExitError
	}
	defer sess.Close()
	return a.runOn(sess, log)
}

// runOn runs the TUI on any session.
func (a *App) runOn(sess session.Session, log *slog.Logger) (code int) {
	newCfg, _ := a.newMoonConfig(false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := append(session.Options(ctx, sess), tui.WithUI(a.ui, a.asciiOnly()), tui.WithAttention(a.attention()))
	if sess.Attached() == "" { // the wizard writes moon files on this machine
		opts = append(opts, tui.WithNewMoon(newCfg))
	}
	model := tui.New(sess.Moons(), opts...)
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
			p := tea.NewProgram(m)
			if r, ok := sess.(interface{ Done() <-chan struct{} }); ok {
				finished := make(chan struct{})
				defer close(finished)
				go func() {
					select {
					case <-r.Done(): // the server went away
						p.Quit()
					case <-finished:
					}
				}()
			}
			_, err := p.Run()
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
