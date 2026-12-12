// Package fallback runs a moon's backup models (US-22): when a model fails
// before its reply has started, with an error another model can fix, the
// same request goes to the next model in the moon's `fallback:` list.
package fallback

import (
	"context"
	"slices"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Entry is one model to try. Model "" keeps the request's model (the
// moon's own); Label names it in notes, errors and usage.
type Entry struct {
	Label  string
	Model  string
	Driver provider.Driver
}

// Driver tries its entries in order. The first entry is the moon's own model.
type Driver struct {
	Entries []Entry
}

func (d *Driver) ID() string       { return d.Entries[0].Driver.ID() }
func (d *Driver) Provider() string { return d.Entries[0].Driver.Provider() }

// PassesMCP follows the moon's own model; a chat-only backup that answers
// instead simply has no tools that turn.
func (d *Driver) PassesMCP() bool { return provider.PassesMCP(d.Entries[0].Driver) }

// LimitsTools needs every model to: any of them may get the request.
func (d *Driver) LimitsTools() bool {
	for _, e := range d.Entries {
		if !provider.LimitsTools(e.Driver) {
			return false
		}
	}
	return true
}

// Capabilities are the access levels every model supports: any of them may
// get the request (US-37).
func (d *Driver) Capabilities() []string {
	out := provider.Capabilities(d.Entries[0].Driver)
	for _, e := range d.Entries[1:] {
		can := provider.Capabilities(e.Driver)
		out = slices.DeleteFunc(slices.Clone(out), func(l string) bool { return !slices.Contains(can, l) })
	}
	return out
}

// Check reports the main model's driver.
func (d *Driver) Check(ctx context.Context) (provider.Status, error) {
	return d.Entries[0].Driver.Check(ctx)
}

// Retryable reports whether another model may succeed where this error
// failed. Cancel, budget, spec and stream errors never switch.
func Retryable(c provider.Code) bool {
	switch c {
	case provider.CodeQuotaExceeded, provider.CodeRateLimited, provider.CodeUnavailable, provider.CodeNotLoggedIn:
		return true
	}
	return false
}

// Stream implements provider.Driver.
func (d *Driver) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	out := make(chan provider.Event, 64)
	go func() {
		defer close(out)
		send := func(e provider.Event) bool {
			select {
			case out <- e:
				return true
			case <-ctx.Done():
				return false
			}
		}
		var tried []string
		for i, e := range d.Entries {
			r := req
			if i > 0 {
				r.Model = e.Model
				if req.Budget != nil {
					if err := req.Budget(); err != nil {
						send(provider.Event{Kind: provider.EventError, Err: asError(err)})
						return
					}
				}
			}
			last := i == len(d.Entries)-1
			perr := d.run(ctx, e, i > 0, r, send)
			if perr == nil || ctx.Err() != nil {
				return
			}
			tried = append(tried, e.Label+" ("+string(perr.Code)+")")
			if !perr.retry || last {
				msg := perr.Message
				if len(tried) > 1 {
					msg += " " + i18n.Sprintf("Models tried: %s.", strings.Join(tried, ", "))
				}
				send(provider.Event{Kind: provider.EventError, Err: &provider.Error{Code: perr.Code, Message: msg}})
				return
			}
			next := d.Entries[i+1].Label
			send(provider.Event{Kind: provider.EventWarning, Text: i18n.Sprintf("%s: %s → trying %s", e.Label, short(perr.Message), next)})
		}
	}()
	return out, nil
}

type failure struct {
	provider.Error
	retry bool
}

// run streams one entry and forwards its events. It returns nil when the
// entry finished (or was cancelled), or the error it ended with; retry is
// false once the reply has started (text, a tool call or a permission
// question), because switching would repeat work the user has seen.
func (d *Driver) run(ctx context.Context, e Entry, backup bool, r provider.Request, send func(provider.Event) bool) *failure {
	ch, err := e.Driver.Stream(ctx, r)
	if err != nil {
		pe := asError(err)
		return &failure{Error: *pe, retry: Retryable(pe.Code)}
	}
	started := false
	var fail *failure
	for ev := range ch {
		switch ev.Kind {
		case provider.EventTextDelta, provider.EventToolCall, provider.EventToolResult, provider.EventPermissionRequest:
			started = true
		case provider.EventUsage:
			if ev.Usage != nil {
				u := *ev.Usage
				u.Model, u.Backup = e.Label, backup
				ev.Usage = &u
			}
		case provider.EventError:
			if ev.Err != nil && ev.Err.Code != provider.CodeStreamParse && fail == nil {
				fail = &failure{Error: *ev.Err, retry: !started && Retryable(ev.Err.Code)}
				continue // sent by Stream: as is, or with the models tried
			}
		}
		if !send(ev) {
			for range ch {
			}
			return nil
		}
	}
	return fail
}

func asError(err error) *provider.Error {
	if pe, ok := err.(*provider.Error); ok {
		return pe
	}
	return &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
}

func short(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\n"); i >= 0 {
		s = s[:i]
	}
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}
