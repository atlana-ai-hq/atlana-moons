package tui

// US-42: the user gives the orchestrator a goal with /goal (or in its
// chat); the orchestrator proposes a plan, shown in its chat, and the user
// answers it with /approve, /edit or /reject. Only an approved plan is
// stored as a goal.

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// PlanStep is one step of a proposed plan.
type PlanStep struct {
	N        int    `json:"n"`
	Title    string `json:"title"`
	Template string `json:"template"`
	Prompt   string `json:"prompt"`
}

// PlanAsk is a plan waiting for the user, or the news that it doesn't wait
// any more (Done; Note says what happened, if anything).
type PlanAsk struct {
	ID    string     `json:"id"`
	Goal  string     `json:"goal"`
	Moon  string     `json:"moon"`
	Steps []PlanStep `json:"steps"`
	Done  bool       `json:"done,omitempty"`
	Note  string     `json:"note,omitempty"`
}

// Plan answers.
const (
	PlanYes  = "yes"
	PlanNo   = "no"
	PlanEdit = "edit"
)

// Goals reaches the project's orchestrator.
type Goals interface {
	// Orchestrator is the running orchestrator's name, or why there is
	// none and how to fix it.
	Orchestrator() (string, error)
	// Plans are the plans waiting now.
	Plans() []PlanAsk
	// PlanUpdates tell each plan that starts or stops waiting. One reader.
	PlanUpdates() <-chan PlanAsk
	// AnswerPlan answers plan id: yes, no with note, or edit with steps.
	AnswerPlan(ctx context.Context, id, answer, note string, steps []PlanStep) error
}

// WithGoals turns on /goal and plan approvals.
func WithGoals(g Goals) Option { return func(m *Model) { m.goals = g } }

// waitingPlan is a plan whose answer waits; seq orders it with the others.
type waitingPlan struct {
	ask PlanAsk
	seq int
}

type planUpdateMsg struct{ a PlanAsk }

// planDoneMsg ends an answer sent in the background.
type planDoneMsg struct {
	from, text string
	err        error
	edit       string // the edited lines, given back when they were refused
}

func init() {
	commandInfos["goal"] = commandInfo{"give the orchestrator a goal; it proposes a plan", []ArgSpec{{"text", ArgText, false}}}
	registerCommand("goal", "/goal <text>", func(m *Model, args []string) error {
		if m.goals == nil {
			return i18n.New("goals aren't available in this session")
		}
		text := strings.TrimSpace(strings.Join(args, " "))
		if text == "" {
			return usageErr(commands["goal"])
		}
		from, g := m.currentName(), m.goals
		m.after = append(m.after, func() tea.Msg { // attached: a call to the server
			name, err := g.Orchestrator()
			return goalMsg{from: from, moon: name, text: text, err: err}
		})
		return nil
	})
}

// goalMsg carries /goal's orchestrator back into Update.
type goalMsg struct {
	from, moon, text string
	err              error
}

// onGoal sends the goal to the orchestrator and opens its chat.
func (m *Model) onGoal(msg goalMsg) tea.Cmd {
	mo := m.byName(msg.moon)
	switch {
	case msg.err != nil:
		m.note(msg.from, roleError, msg.err.Error())
	case mo == nil:
		m.note(msg.from, roleError, i18n.Sprintf("orchestrator_missing: %s isn't running in this session", msg.moon))
	default:
		m.SelectMoon(msg.moon)
		if err := mo.Send(m.ctx, msg.text); err != nil {
			m.note(msg.moon, roleError, err.Error())
		}
	}
	m.refresh()
	return nil
}

// loadPlans shows the plans waiting already (on the server an attached TUI
// joins).
func (m *Model) loadPlans() {
	if m.goals == nil {
		return
	}
	for _, a := range m.goals.Plans() {
		m.onPlan(a)
	}
}

func (m *Model) listenPlans() tea.Cmd {
	if m.goals == nil {
		return nil
	}
	ch := m.goals.PlanUpdates()
	return func() tea.Msg {
		a, ok := <-ch
		if !ok {
			return nil
		}
		return planUpdateMsg{a}
	}
}

// onPlan shows a new plan in the orchestrator's chat, or forgets one that
// was answered or withdrawn.
func (m *Model) onPlan(a PlanAsk) {
	i := slices.IndexFunc(m.plans, func(w waitingPlan) bool { return w.ask.ID == a.ID })
	if a.Done {
		if i >= 0 {
			m.plans = slices.Delete(m.plans, i, i+1)
		}
		if m.planEdit == a.ID {
			m.planEdit = ""
		}
		if a.Note != "" {
			m.note(a.Moon, roleNote, a.Note)
		}
		return
	}
	if i >= 0 {
		return
	}
	m.askSeq++
	m.plans = append(m.plans, waitingPlan{ask: a, seq: m.askSeq})
	m.note(a.Moon, roleNote, planText(a))
}

// planText is a plan as the orchestrator's chat shows it.
func planText(a PlanAsk) string {
	var b strings.Builder
	b.WriteString(i18n.Sprintf("%s proposes a plan of %d steps:", a.Moon, len(a.Steps)))
	for _, s := range a.Steps {
		fmt.Fprintf(&b, "\n%d. %s · @%s", s.N, s.Title, s.Template)
		if p := oneLine(s.Prompt, 160); p != "" {
			b.WriteString("\n   " + p)
		}
	}
	b.WriteString("\n" + i18n.T("/approve stores it as a goal; /edit lets you change the steps; /reject <text> sends it back with what to change."))
	return b.String()
}

// oneLine is text on one line, cut at n runes.
func oneLine(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return text
}

// planTarget is the plan an answer goes to: the open chat's, unless the
// open chat is a task waiting for its merge; else the oldest waiting
// approval, when that is a plan.
func (m *Model) planTarget() (PlanAsk, bool) {
	if len(m.plans) == 0 {
		return PlanAsk{}, false
	}
	cur := m.currentName()
	for _, w := range m.plans {
		if w.ask.Moon == cur {
			return w.ask, true
		}
	}
	if slices.ContainsFunc(m.merges, func(w waiting) bool { return w.id == cur }) {
		return PlanAsk{}, false
	}
	oldest := m.plans[0].seq
	if len(m.merges) > 0 && m.merges[0].seq < oldest || len(m.props.queue) > 0 && m.props.queue[0].seq < oldest {
		return PlanAsk{}, false
	}
	return m.plans[0].ask, true
}

// answerPlan sends an answer in the background.
func (m *Model) answerPlan(a PlanAsk, answer, note string, steps []PlanStep, edit string) {
	from, g, ctx := m.currentName(), m.goals, m.ctx
	m.after = append(m.after, func() tea.Msg {
		err := g.AnswerPlan(ctx, a.ID, answer, note, steps)
		var text string
		switch answer {
		case PlanYes:
			text = i18n.Sprintf("plan approved: goal %s is stored, and %s goes on", a.Goal, a.Moon)
		case PlanEdit:
			text = i18n.Sprintf("edited plan approved: goal %s is stored, and %s goes on", a.Goal, a.Moon)
		default:
			text = i18n.Sprintf("plan rejected; %s has what you said", a.Moon)
		}
		return planDoneMsg{from: from, err: err, text: text, edit: edit}
	})
}

func (m *Model) approvePlan(a PlanAsk, note string) {
	m.planEdit = ""
	m.answerPlan(a, PlanYes, note, nil, "")
}

func (m *Model) rejectPlan(a PlanAsk, text string) error {
	if strings.TrimSpace(text) == "" {
		return i18n.New("say why, so the orchestrator can do better: /reject <text>")
	}
	m.planEdit = ""
	m.answerPlan(a, PlanNo, text, nil, "")
	return nil
}

// editPlan puts the plan's steps in the prompt, one per line; sending them
// approves the edited plan.
func (m *Model) editPlan(a PlanAsk) {
	m.planEdit = a.ID
	m.SelectMoon(a.Moon)
	m.props.prefill = planLines(a.Steps)
	m.note(a.Moon, roleNote, i18n.T("Edit the steps, one per line as `n. template | title | prompt`, and send them. /approve or /reject still answer the plan as it was."))
}

// planLines writes steps as `n. template | title | prompt` lines.
func planLines(steps []PlanStep) string {
	lines := make([]string, len(steps))
	for i, s := range steps {
		lines[i] = fmt.Sprintf("%d. %s | %s | %s", s.N, s.Template, s.Title, oneLine(s.Prompt, 1<<20))
	}
	return strings.Join(lines, "\n")
}

// parsePlan reads the lines planLines wrote, as the user edited them.
func parsePlan(text string) ([]PlanStep, error) {
	var steps []PlanStep
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if dot := strings.Index(line, "."); dot > 0 {
			if _, err := strconv.Atoi(line[:dot]); err == nil {
				line = strings.TrimSpace(line[dot+1:])
			}
		}
		parts := strings.SplitN(line, "|", 3)
		if len(parts) != 3 {
			return nil, i18n.Errorf("step %d: write it as `n. template | title | prompt`", len(steps)+1)
		}
		steps = append(steps, PlanStep{
			N:        len(steps) + 1,
			Template: strings.TrimPrefix(strings.TrimSpace(parts[0]), "@"),
			Title:    strings.TrimSpace(parts[1]),
			Prompt:   strings.TrimSpace(parts[2]),
		})
	}
	if len(steps) == 0 {
		return nil, i18n.New("the plan has no steps; /reject <text> turns it down")
	}
	return steps, nil
}

// sendPlanEdit takes what was typed in the orchestrator's chat during /edit
// as the edited plan; false when no edit waits there.
func (m *Model) sendPlanEdit(text string) bool {
	if m.planEdit == "" {
		return false
	}
	i := slices.IndexFunc(m.plans, func(w waitingPlan) bool { return w.ask.ID == m.planEdit })
	if i < 0 {
		m.planEdit = ""
		return false
	}
	a := m.plans[i].ask
	if m.currentName() != a.Moon {
		return false
	}
	steps, err := parsePlan(text)
	if err != nil {
		m.note(a.Moon, roleError, err.Error())
		return true
	}
	m.planEdit = ""
	m.ta.Reset()
	m.answerPlan(a, PlanEdit, "", steps, text)
	return true
}

func (m *Model) onPlanDone(msg planDoneMsg) tea.Cmd {
	if msg.err != nil {
		m.note(msg.from, roleError, msg.err.Error())
		if msg.edit != "" && m.ta.Value() == "" { // let the user fix the lines
			if i := slices.IndexFunc(m.plans, func(w waitingPlan) bool { return w.ask.Moon == msg.from }); i >= 0 {
				m.planEdit = m.plans[i].ask.ID
				m.ta.SetValue(msg.edit)
			}
		}
	} else {
		m.note(msg.from, roleNote, msg.text)
	}
	m.refresh()
	return nil
}
