package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/signal"
	"syscall"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchestrator"
	"github.com/atlana-ai-hq/atlana-moons/internal/plan"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/localapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

// rolesIntegrate is `moons roles integrate <moon>` (US-29): it merges the
// worker's stream on the local integration branch once the orchestrator's
// model finds that it matches the plan's specs. Deprecated (US-46): task
// approval is the one merge flow; it goes in the release after v0.3.0.
func (a *App) rolesIntegrate(args []string) int {
	a.errorf(i18n.T("`roles integrate` is deprecated and goes away in the next release: approve a task instead (/approve in the app, or moons tasks approve <id>)"))
	if len(args) != 1 || args[0] == "" || args[0][0] == '-' {
		a.errorf(i18n.T("usage: moons roles integrate <moon>"))
		return ExitInvalid
	}
	res, ok := a.load(a.roots(""))
	if !ok {
		return ExitError
	}
	var orchs []moonspec.Loaded
	for _, l := range res.Moons {
		if l.Valid && l.Moon.RoleEnforced() && l.Moon.EffectiveRole() == moonspec.RoleOrchestrator {
			orchs = append(orchs, l)
		}
	}
	if len(orchs) != 1 {
		a.errorf(i18n.Sprintf("a project needs exactly one valid moon with `role: orchestrator` to check streams; it has %d", len(orchs)))
		return ExitInvalid
	}
	p, err := a.plan()
	if err == nil && p == nil {
		err = &plan.Error{Message: i18n.T("no plan found; point .atlana/plan at its folder")}
	}
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	r, err := a.engine().Integrate(ctx, p, args[0], a.asker(orchs[0], args[0]))
	for _, c := range r.TechSpec {
		mark := i18n.T("pass")
		if !c.Pass {
			mark = i18n.T("FAIL")
		}
		fmt.Fprintf(a.Stdout, "%s  %s: %s\n", mark, c.Section, c.Notes)
	}
	if err != nil {
		return a.worktreeError(err)
	}
	if r.Status != orchestrator.Pass {
		a.errorf(i18n.Sprintf("%s: stream %s isn't done: %s", worktree.CodeIntegrateFailed, r.StreamID, r.Reason))
		return ExitError
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("stream %s is merged on the local branch %s; %s is free", r.StreamID, r.Branch, r.Worker))
	fmt.Fprintln(a.Stdout, i18n.Sprintf("review and test %s, then merge it into your branch; nothing was pushed", r.Branch))
	return ExitOK
}

// asker sends a prompt to the orchestrator's provider as one call outside its
// chat, like a group turn, and logs the tokens for `moons usage`.
func (a *App) asker(l moonspec.Loaded, worker string) orchestrator.Ask {
	return func(ctx context.Context, prompt string) (string, error) {
		st := store.New(a.stateDir(l))
		if _, paused := st.Paused(l.Moon.Name); paused {
			return "", errors.New(i18n.Sprintf("%s is paused; run `moons resume %s` to let it go on", l.Moon.Name, l.Moon.Name))
		}
		drivers := map[string]provider.Driver{}
		for _, d := range a.drivers() {
			drivers[d.Provider()+"/"+string(driverMode(d))] = d
		}
		d, ok := a.driverFor(drivers, l.Moon)
		if !ok {
			return "", errors.New(i18n.Sprintf("provider %s with auth %s isn't supported yet", l.Moon.Provider, l.Moon.Auth))
		}
		approve := func(ld *localapi.Driver) { ld.Approve = a.endpointApprover(l.Moon.Name, nil) }
		if ld, ok := d.(*localapi.Driver); ok {
			approve(ld)
		}
		d = a.withFallback(drivers, l.Moon, d, approve)
		fmt.Fprintln(a.Stdout, i18n.Sprintf("%s (%s) is checking the changes against the spec…", l.Moon.Name, modelLabel(l.Moon.Provider, l.Moon.Model)))
		text, u, err := group.DriverMember{Spec: l.Moon, Driver: d, System: moon.SystemPrompt(l.Moon)}.Ask(ctx, prompt, nil)
		if u.In+u.Out > 0 {
			rec := store.Record{TS: time.Now().UTC(), Role: store.RoleSystem, Text: "checked the stream of " + worker,
				Usage: &store.Usage{In: u.In, Out: u.Out, Cached: u.Cached, CostUSD: u.CostUSD, Estimated: u.Estimated, Model: u.Model}}
			if lerr := st.Append(l.Moon.Name, rec); lerr != nil {
				log, done := a.logger()
				log.Warn("moon log", slog.String("err", lerr.Error()))
				done()
			}
		}
		return text, err
	}
}
