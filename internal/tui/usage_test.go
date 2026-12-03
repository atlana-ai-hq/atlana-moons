package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/usage"
)

func TestUsageFrame(t *testing.T) {
	var asked []usage.By
	m := model(newFake("moon-a"))
	WithUsage(func(by usage.By) ([]usage.Row, error) {
		asked = append(asked, by)
		return []usage.Row{
			{Name: "moon-a", In: 300, Out: 60, CostUSD: 0.03, CostKnown: true},
			{Name: "moon-b", In: 40, Out: 8},
		}, nil
	})(m)
	command(m, "/usage")
	golden.RequireEqual(t, frame(m))

	command(m, "/usage group")
	if len(asked) != 2 || asked[1] != usage.ByGroup {
		t.Fatalf("asked %v", asked)
	}
}

func TestUsageCommandErrors(t *testing.T) {
	m := model(newFake("moon-a"))
	command(m, "/usage")
	if !strings.Contains(frame(m), "usage reports aren't available") {
		t.Errorf("no report source:\n%s", frame(m))
	}
	m = model(newFake("moon-a")) // a failed command keeps its text in the prompt
	WithUsage(func(usage.By) ([]usage.Row, error) { return nil, errors.New("disk on fire") })(m)
	command(m, "/usage")
	if !strings.Contains(frame(m), "disk on fire") {
		t.Errorf("report error not shown:\n%s", frame(m))
	}
	m = model(newFake("moon-a"))
	WithUsage(func(usage.By) ([]usage.Row, error) { return nil, nil })(m)
	command(m, "/usage day")
	if !strings.Contains(frame(m), "/usage [moon|channel|group]") {
		t.Errorf("bad grouping:\n%s", frame(m))
	}
	if got := usageText(usage.ByMoon, nil); got != "no token usage recorded yet" {
		t.Errorf("empty text %q", got)
	}
}
