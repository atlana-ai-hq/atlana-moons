package budget

import (
	"context"
	"errors"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Guard is a driver that checks the project's budget before each call and
// charges it after (deterministic-first US-4). It wraps each moon's driver,
// backups included, so every call the app makes goes through one.
type Guard struct {
	Inner  provider.Driver
	Ledger *Ledger
	// Also, when set, is asked too before each call with its estimate: a
	// goal's budget for a task's moon. An error refuses the call.
	Also func(est int) error
}

var _ provider.Driver = (*Guard)(nil)

func (g *Guard) ID() string       { return g.Inner.ID() }
func (g *Guard) Provider() string { return g.Inner.Provider() }
func (g *Guard) Check(ctx context.Context) (provider.Status, error) {
	return g.Inner.Check(ctx)
}

// PassesMCP, LimitsTools and Capabilities are the wrapped driver's.
func (g *Guard) PassesMCP() bool        { return provider.PassesMCP(g.Inner) }
func (g *Guard) LimitsTools() bool      { return provider.LimitsTools(g.Inner) }
func (g *Guard) Capabilities() []string { return provider.Capabilities(g.Inner) }

// Stream refuses a call the budget doesn't allow, with no call made.
// Otherwise it passes the events on and charges the call when it ends: the
// usage the provider reported, or an estimate, which it also sends on, so
// a call never counts as nothing.
func (g *Guard) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	est := Estimate(req)
	if g.Also != nil {
		if err := g.Also(est); err != nil {
			return nil, err
		}
	}
	call, err := g.Ledger.Begin(est)
	if err != nil {
		return nil, err
	}
	before := req.Budget
	req.Budget = func() error { // before a backup model, within this call
		if before != nil {
			if err := before(); err != nil {
				return err
			}
		}
		if g.Also != nil {
			if err := g.Also(0); err != nil {
				return err
			}
		}
		return g.Ledger.Check()
	}
	in, err := g.Inner.Stream(ctx, req)
	if err != nil {
		call.End(provider.Usage{}, isRateLimit(err))
		return nil, err
	}
	out := make(chan provider.Event, cap(in)+1)
	go func() {
		defer close(out)
		var used provider.Usage
		seen, failed, limited, chars := false, false, false, 0
		for e := range in {
			switch e.Kind {
			case provider.EventUsage:
				if e.Usage != nil {
					seen = true
					used.In += e.Usage.In
					used.Out += e.Usage.Out
					used.Estimated = used.Estimated || e.Usage.Estimated
				}
			case provider.EventTextDelta:
				chars += len(e.Text)
			case provider.EventError:
				if e.Err != nil && e.Err.Code != provider.CodeStreamParse {
					failed, limited = true, e.Err.Code == provider.CodeRateLimited
				}
			}
			out <- e
		}
		// No usage: estimate it, unless the provider refused the call
		// before it streamed anything (not logged in, rate limited).
		if !seen && (chars > 0 || ctx.Err() != nil || !failed) {
			used = provider.Usage{In: est, Out: chars/4 + 1, Estimated: true}
			out <- provider.Event{Kind: provider.EventUsage, Usage: &used}
		}
		call.End(used, limited)
	}()
	return out, nil
}

func isRateLimit(err error) bool {
	var pe *provider.Error
	return errors.As(err, &pe) && pe.Code == provider.CodeRateLimited
}
