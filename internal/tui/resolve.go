package tui

// US-50: /resolve starts a task that resolves a task's merge conflict, in a
// fresh worktree with both sides merged and the conflicts left in place.

import (
	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

func init() {
	commandInfos["resolve"] = commandInfo{"start a task that resolves a task's merge conflict", []ArgSpec{{"task", ArgText, true}, {"moon", ArgMoon, true}}}
	registerCommand("resolve", "/resolve [task] [@moon]", func(m *Model, args []string) error {
		// @moon names the resolver's template when it isn't a task.
		var name string
		var rest []string
		for _, a := range args {
			if mo := m.byName(trimAt(a)); a != trimAt(a) && mo != nil && !isTask(mo) {
				if name != "" {
					return usageErr(commands["resolve"])
				}
				name = trimAt(a)
				continue
			}
			rest = append(rest, a)
		}
		id, err := m.taskTarget(rest)
		if err != nil {
			return err
		}
		from, d, ctx := m.currentName(), m.tasks, m.ctx
		m.note(from, roleNote, i18n.Sprintf("starting a task that resolves %s's conflict…", id))
		m.after = append(m.after, func() tea.Msg { // git makes the worktree: off the update loop
			t, note, err := d.Resolve(ctx, id, name)
			return delegatedMsg{task: t, note: note, from: from, err: err}
		})
		return nil
	})
}

func trimAt(s string) string {
	if len(s) > 1 && s[0] == '@' {
		return s[1:]
	}
	return s
}
