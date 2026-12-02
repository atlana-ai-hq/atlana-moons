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
}

// Name implements Member.
func (d DriverMember) Name() string { return d.Spec.Name }

// Lead implements Member.
func (d DriverMember) Lead() bool { return d.Spec.Lead }

// Ask implements Member.
func (d DriverMember) Ask(ctx context.Context, prompt string, delta func(string)) (string, provider.Usage, error) {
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
