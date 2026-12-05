package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/fallback"
)

type stubDriver struct{ id string }

func (s stubDriver) ID() string       { return s.id }
func (s stubDriver) Provider() string { return s.id }
func (s stubDriver) Check(context.Context) (provider.Status, error) {
	return provider.Status{}, nil
}
func (s stubDriver) Stream(context.Context, provider.Request) (<-chan provider.Event, error) {
	return nil, nil
}

func TestWithFallback(t *testing.T) {
	var errb bytes.Buffer
	a := &App{Stderr: &errb}
	drivers := map[string]provider.Driver{"opencode/subscription": stubDriver{"oc"}, "claude/subscription": stubDriver{"cl"}}
	main := drivers["opencode/subscription"]
	m := moonspec.Moon{Name: "m", Provider: "opencode", Auth: "subscription", Model: "free", Fallback: []moonspec.Fallback{
		{Provider: "opencode", Auth: "subscription", Model: "ollama/qwen"},
		{Provider: "grok", Auth: "api_key"}, // no driver: skipped
		{Provider: "claude", Auth: "subscription"},
	}}
	d, ok := a.withFallback(drivers, m, main, nil).(*fallback.Driver)
	if !ok || len(d.Entries) != 3 {
		t.Fatalf("got %#v", d)
	}
	if d.Entries[0].Label != "opencode free" || d.Entries[1].Label != "opencode ollama/qwen" || d.Entries[1].Model != "ollama/qwen" || d.Entries[2].Label != "claude" {
		t.Errorf("entries %+v", d.Entries)
	}
	if !strings.Contains(errb.String(), "skipping fallback.1") {
		t.Errorf("stderr %q", errb.String())
	}
	m.Fallback = nil
	if a.withFallback(drivers, m, main, nil) != main {
		t.Error("no fallback must keep the driver")
	}
}
