package group

import (
	"context"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// DriverMember makes a moon a group member by calling its provider driver
// directly with the moon's system prompt. A group turn doesn't enter the
// moon's own chat history. Any provider works, so a group can mix them.
type DriverMember struct {
	Spec   moonspec.Moon
	Driver provider.Driver
	System string // the moon's system prompt (moon.SystemPrompt)
	// Budget, when set, is the moon's token budget (*moon.Moon): a turn is
	// refused once it is used up, and every turn is charged to it (US-13).
	Budget Budget
}

// Budget is a moon's token budget as a group member sees it.
type Budget interface {
	CheckBudget() error
	Charge(u provider.Usage)
}

// Watched is a Budget that can also stop its moon and check what it says
// (*moon.Moon, US-28).
type Watched interface {
	Guard(ctx context.Context) (context.Context, context.CancelFunc)
	WatchReply(text string) string
}

// Name implements Member.
func (d DriverMember) Name() string { return d.Spec.Name }

// Lead implements Member.
func (d DriverMember) Lead() bool { return d.Spec.Lead }

// Ask implements Member.
func (d DriverMember) Ask(ctx context.Context, prompt string, delta func(string)) (text string, usage provider.Usage, err error) {
	if d.Budget != nil {
		if err := d.Budget.CheckBudget(); err != nil {
			return "", provider.Usage{}, err
		}
		defer func() { d.Budget.Charge(usage) }()
	}
	w, ok := d.Budget.(Watched)
	if !ok {
		return d.ask(ctx, prompt, delta)
	}
	ctx, done := w.Guard(ctx)
	defer done()
	text, usage, err = d.ask(ctx, prompt, delta)
	return w.WatchReply(text), usage, err
}

func (d DriverMember) ask(ctx context.Context, prompt string, delta func(string)) (string, provider.Usage, error) {
	events, err := d.Driver.Stream(ctx, provider.Request{
		Model: d.Spec.Model, System: d.System,
		Messages: []provider.Message{{Role: "user", Text: prompt}},
	})
	if err != nil {
		return "", provider.Usage{}, err
	}
	var (
		b     strings.Builder
		usage provider.Usage
		fail  error
	)
	for e := range events {
		switch e.Kind {
		case provider.EventTextDelta:
			b.WriteString(e.Text)
			if delta != nil {
				delta(e.Text)
			}
		case provider.EventUsage, provider.EventDone:
			if e.Usage != nil {
				usage = *e.Usage
			}
		case provider.EventError:
			if e.Err != nil && e.Err.Code != provider.CodeStreamParse {
				fail = e.Err
			}
		}
	}
	if fail == nil && ctx.Err() != nil {
		fail = ctx.Err()
	}
	return b.String(), usage, fail
}
