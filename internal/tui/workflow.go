package tui

// Deterministic-first US-4: /workflow runs the project's workflows and
// answers their gates. Only a person types it.

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// Workflower answers /workflow; chat is where it was typed, and the run's
// notes go there. The app's Delegator implements it.
type Workflower interface {
	Workflow(ctx context.Context, chat string, args []string) (string, error)
}

// GateAnswerer answers one gate as the person saw it: approval is the
// question's ID, and a gate that asks again since isn't answered.
type GateAnswerer interface {
	AnswerGate(ctx context.Context, approval, run, step string, yes bool, note string) (string, error)
}

func init() {
	commandInfos["workflow"] = commandInfo{"run a workflow from .moons/workflows, see its runs, answer its gates", []ArgSpec{{"action", ArgText, true}}}
	registerCommand("workflow", "/workflow [list] | run <name> | status [run] | approve <run> <step> [note] | reject <run> <step> <why> | cancel <run> | resume <run>", func(m *Model, args []string) error {
		w, ok := m.tasks.(Workflower)
		if m.tasks == nil || !ok {
			return i18n.New("workflows aren't available in this session")
		}
		from := m.currentName()
		gate := ""
		if len(args) > 2 && (args[0] == "approve" || args[0] == "reject") {
			gate = m.gateOf(args[1], args[2])
		}
		m.after = append(m.after, func() tea.Msg {
			text, err := w.Workflow(context.Background(), from, args)
			return taskDoneMsg{from: from, err: err, text: text, gate: gate}
		})
		return nil
	})
}
