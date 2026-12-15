package tui

// US-35: /remote shows what remote: in moons.yaml does with approved work,
// and turns it off (or back on) for this run.

import (
	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// Remoter answers /remote; arg is "", "on" or "off". The app's Delegator
// implements it.
type Remoter interface {
	Remote(arg string) (status string, err error)
}

func init() {
	commandInfos["remote"] = commandInfo{"show what remote: does with approved work, or turn it off or on for this run", []ArgSpec{{"on|off", ArgText, true}}}
	registerCommand("remote", "/remote [on|off]", func(m *Model, args []string) error {
		if len(args) > 1 || len(args) == 1 && args[0] != "on" && args[0] != "off" {
			return usageErr(commands["remote"])
		}
		r, ok := m.tasks.(Remoter)
		if m.tasks == nil || !ok {
			return i18n.New("remote PRs aren't available in this session")
		}
		arg := ""
		if len(args) == 1 {
			arg = args[0]
		}
		from := m.currentName()
		m.after = append(m.after, func() tea.Msg {
			text, err := r.Remote(arg)
			return taskDoneMsg{from: from, err: err, text: text}
		})
		return nil
	})
}
