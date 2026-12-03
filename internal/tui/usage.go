package tui

import (
	"fmt"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/usage"
)

// UsageReport returns the token usage rows for a grouping (usage.Report
// over the app's state folders).
type UsageReport func(by usage.By) ([]usage.Row, error)

// WithUsage turns on /usage (US-13).
func WithUsage(r UsageReport) Option { return func(m *Model) { m.usageReport = r } }

func init() {
	registerCommand("usage", "/usage [moon|channel|group]", func(m *Model, args []string) error {
		if m.usageReport == nil {
			return i18n.New("usage reports aren't available")
		}
		by := usage.ByMoon
		if len(args) > 1 {
			return usageErr(commands["usage"])
		}
		if len(args) == 1 {
			by = usage.By(args[0])
			if by != usage.ByMoon && by != usage.ByChannel && by != usage.ByGroup {
				return usageErr(commands["usage"])
			}
		}
		rows, err := m.usageReport(by)
		if err != nil {
			return err
		}
		m.note(m.currentName(), roleNote, usageText(by, rows))
		return nil
	})
}

// usageText is the report as a note: one line per row, largest first.
func usageText(by usage.By, rows []usage.Row) string {
	if len(rows) == 0 {
		return i18n.T("no token usage recorded yet")
	}
	var b strings.Builder
	switch by {
	case usage.ByChannel:
		b.WriteString(i18n.T("Tokens by channel"))
	case usage.ByGroup:
		b.WriteString(i18n.T("Tokens by group"))
	default:
		b.WriteString(i18n.T("Tokens by moon, groups and channels included"))
	}
	for _, r := range rows {
		name := r.Name
		if r.Label != "" {
			name = r.Label
		}
		line := i18n.Sprintf("%s: %d tokens (%d in / %d out)", name, r.Tokens(), r.In, r.Out)
		if r.CostKnown {
			line += fmt.Sprintf(" · $%.4f", r.CostUSD)
		}
		b.WriteString("\n" + line)
	}
	return b.String()
}
