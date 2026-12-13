package tui

import (
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// /distribute (US-47) starts the plan's ready streams as tasks of the free
// workers; --dry-run only says who would get what.
func init() {
	commandInfos["distribute"] = commandInfo{"start the plan's ready streams as tasks of the free workers", []ArgSpec{{"--dry-run", ArgText, true}}}
	registerCommand("distribute", "/distribute [--dry-run]", func(m *Model, args []string) error {
		dry := len(args) == 1 && args[0] == "--dry-run"
		if len(args) > 1 || (len(args) == 1 && !dry) {
			return usageErr(commands["distribute"])
		}
		d, ok := m.tasks.(Distributor)
		if m.tasks == nil || !ok {
			return i18n.New("tasks aren't available in this session")
		}
		from, ctx := m.currentName(), m.ctx
		if !dry {
			m.note(from, roleNote, i18n.T("starting the plan's ready streams…"))
		}
		m.after = append(m.after, func() tea.Msg {
			text, err := d.Distribute(ctx, dry)
			text = strings.TrimSpace(text)
			if err != nil && text != "" {
				err = errors.New(text + "\n" + err.Error())
			}
			return taskDoneMsg{from: from, err: err, text: text}
		})
		return nil
	})
}
