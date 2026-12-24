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

	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// PlanStep is one step of a proposed plan.
type PlanStep struct {
	N        int    `json:"n"`
	Title    string `json:"title"`
	Template string `json:"template"`
	Prompt   string `json:"prompt"`
}

// GoalAsk is a plan (US-42) or a delegation (US-43) waiting for the user,
// or the news that it doesn't wait any more (Done; Note says what
// happened, if anything). A note kind is only news for the chat.
type GoalAsk struct {
	ID      string     `json:"id"`
	Kind    string     `json:"kind"` // "plan", "delegate" or "note"
	Goal    string     `json:"goal"`
	Moon    string     `json:"moon"`
	Steps   []PlanStep `json:"steps"`
	Changed bool       `json:"changed,omitempty"` // a delegation that isn't the plan's step as it was
	// A proposed moon (US-44); Clash: a moon has its name already.
	Proposal *MoonProposal `json:"proposal,omitempty"`
	Clash    bool          `json:"clash,omitempty"`
	Done     bool          `json:"done,omitempty"`
	Note     string        `json:"note,omitempty"`
	Parent   string        `json:"parent,omitempty"` // a sub-goal's plan: its parent goal (US-52)
}

// MoonProposal is a moon the orchestrator proposes (US-44).
type MoonProposal struct {
	Name     string   `json:"name"`
	Provider string   `json:"provider"`
	Purpose  string   `json:"purpose"`
	Tasks    []string `json:"tasks,omitempty"`
	Access   string   `json:"access,omitempty"`
	Role     string   `json:"role"`
}

// Ask kinds.
const (
	AskPlan     = "plan"
	AskDelegate = "delegate"
	AskMoon     = "moon"
)

// MoonCreated answers a proposed moon the wizard wrote unchanged; PlanEdit
// with the name, one it changed.
const MoonCreated = "created"

// Plan answers; PlanRest approves a delegation and the goal's later ones.
const (
	PlanYes  = "yes"
	PlanNo   = "no"
	PlanEdit = "edit"
	PlanRest = "rest"
)

// Goals reaches the project's orchestrator.
type Goals interface {
	// Orchestrator picks the running orchestrator a goal goes to (US-52):
	// to when given, else open (the chat's moon) when it is one, else the
	// default, else the only one. With several and none of those, choose
	// lists them for the user to pick. err says why there is none and how
	// to fix it.
	Orchestrator(to, open string) (name string, choose []string, err error)
	// Asks are the plans and delegations waiting now.
	Asks() []GoalAsk
	// AskUpdates tell each ask that starts or stops waiting, and each
	// note. One reader.
	AskUpdates() <-chan GoalAsk
	// Answer answers ask id: yes, no with note, edit with steps (a plan),
	// or rest (a delegation and the goal's later ones).
	Answer(ctx context.Context, id, answer, note string, steps []PlanStep) error
	// Resume lets a stopped goal go on (US-43); a budget above 0 replaces
	// its token budget (US-49).
	Resume(id string, budget int) error
	// SetBudget is /goal --budget: the token budget of orch's next goal
	// approved; 0 means the project's default (US-49).
	SetBudget(orch string, tokens int) error
}

// WithGoals turns on /goal and plan approvals.
func WithGoals(g Goals) Option { return func(m *Model) { m.goals = g } }

// waitingPlan is a plan whose answer waits; seq orders it with the others.
type waitingPlan struct {
	ask GoalAsk
	seq int
}

type planUpdateMsg struct{ a GoalAsk }

// planDoneMsg ends an answer sent in the background.
type planDoneMsg struct {
	from, text string
	err        error
	edit       string // the edited lines, given back when they were refused
}

func init() {
	commandInfos["goal"] = commandInfo{"give an orchestrator a goal; it proposes a plan", []ArgSpec{{"text", ArgText, false}}}
	registerCommand("goal", "/goal [--to <orchestrator>] [--budget <tokens>] <text>", func(m *Model, args []string) error {
		if m.goals == nil {
			return i18n.New("goals aren't available in this session")
		}
		budget, args, err := budgetFlag(args)
		if err != nil {
			return err
		}
		to, args, err := toFlag(args)
		if err != nil {
			return err
		}
		text := strings.TrimSpace(strings.Join(args, " "))
		if text == "" {
			return usageErr(commands["goal"])
		}
		from, g := m.currentName(), m.goals
		m.after = append(m.after, func() tea.Msg { // attached: a call to the server
			name, choose, err := g.Orchestrator(to, from)
			if err != nil || len(choose) > 0 {
				return goalMsg{from: from, text: text, budget: budget, choose: choose, err: err}
			}
			if err := g.SetBudget(name, budget); err != nil {
				return goalMsg{from: from, err: err}
			}
			return goalMsg{from: from, moon: name, text: text}
		})
		return nil
	})
}

// toFlag takes --to <orchestrator> (or --to=<orchestrator>) out of args
// (US-52): "" when there is none.
func toFlag(args []string) (string, []string, error) {
	for i, a := range args {
		v, val, eq := strings.Cut(a, "=")
		if v != "--to" {
			continue
		}
		end := i + 1
		if !eq {
			if end >= len(args) {
				return "", nil, i18n.New("--to needs an orchestrator's name, like --to backend-lead")
			}
			val, end = args[end], end+1
		}
		return strings.TrimPrefix(val, "@"), append(slices.Clone(args[:i]), args[end:]...), nil
	}
	return "", args, nil
}

// budgetFlag takes --budget <tokens> (or --budget=<tokens>) out of args
// (US-49): 0 when there is none. It may come anywhere: when /goal asks for
// its text, the flags typed go after it.
func budgetFlag(args []string) (int, []string, error) {
	for i, a := range args {
		v, val, eq := strings.Cut(a, "=")
		if v != "--budget" {
			continue
		}
		end := i + 1
		if !eq {
			if end >= len(args) {
				return 0, nil, i18n.New("--budget needs a token count, like --budget 200k")
			}
			val, end = args[end], end+1
		}
		n, err := goal.ParseTokens(val)
		if err != nil {
			return 0, nil, err
		}
		return n, append(slices.Clone(args[:i]), args[end:]...), nil
	}
	return 0, args, nil
}

// goalMsg carries /goal's orchestrator back into Update; choose, the
// orchestrators to pick from (US-52).
type goalMsg struct {
	from, moon, text string
	budget           int
	choose           []string
	err              error
}

// onGoal sends the goal to the orchestrator and opens its chat, or asks
// which orchestrator to give it to.
func (m *Model) onGoal(msg goalMsg) tea.Cmd {
	mo := m.byName(msg.moon)
	switch {
	case msg.err != nil:
		m.note(msg.from, roleError, msg.err.Error())
	case len(msg.choose) > 0:
		m.pickOrchestrator(msg)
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

// pickOrchestrator asks which orchestrator gets the goal, then runs /goal
// again with --to (US-52).
func (m *Model) pickOrchestrator(msg goalMsg) {
	rest := []string{msg.text}
	if msg.budget > 0 {
		rest = append([]string{"--budget", strconv.Itoa(msg.budget)}, rest...)
	}
	p := &argPrompt{cmd: "goal", specs: []ArgSpec{{"orchestrator", ArgMoon, false}}, values: make([][]string, 1), rest: rest, flag: "--to", at: -1}
	m.nextQuestion(p)
	p.options = nil
	for _, n := range msg.choose {
		p.options = append(p.options, "@"+n)
	}
	m.pal.asking = p
}

// loadPlans shows the plans waiting already (on the server an attached TUI
// joins).
func (m *Model) loadPlans() {
	if m.goals == nil {
		return
	}
	for _, a := range m.goals.Asks() {
		m.onPlan(a)
	}
}

func (m *Model) listenPlans() tea.Cmd {
	if m.goals == nil {
		return nil
	}
	ch := m.goals.AskUpdates()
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
func (m *Model) onPlan(a GoalAsk) {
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
	m.logEvent(logDecision, a.Moon)
	switch a.Kind {
	case AskDelegate:
		m.note(a.Moon, roleNote, delegateText(a))
		return
	case AskMoon:
		m.note(a.Moon, roleNote, moonText(a))
		return
	}
	m.note(a.Moon, roleNote, planText(a))
}

// moonText is a proposed moon as the orchestrator's chat shows it.
func moonText(a GoalAsk) string {
	p := a.Proposal
	if p == nil {
		return ""
	}
	access := p.Access
	if access == "" {
		access = "none"
	}
	var b strings.Builder
	b.WriteString(i18n.Sprintf("%s proposes a new moon @%s (%s, %s, access %s): %s", a.Moon, p.Name, p.Role, p.Provider, access, p.Purpose))
	for _, t := range p.Tasks {
		b.WriteString("\n   - " + oneLine(t, 160))
	}
	if a.Clash {
		b.WriteString("\n" + i18n.Sprintf("a moon named %s exists already: /approve opens the wizard on the name", p.Name))
	}
	b.WriteString("\n" + i18n.T("/approve opens the new-moon wizard with it; /edit opens it at the first step; /reject <text> turns it down."))
	return b.String()
}

// openMoonWizard answers a proposed moon through the /new wizard (US-44);
// without one (attached), /approve writes it on the server as proposed.
func (m *Model) openMoonWizard(a GoalAsk, edit bool) error {
	if m.newMoon == nil {
		if edit {
			return i18n.New("the wizard runs where the moon files are: /edit from the server's terminal, or /approve to write it as proposed")
		}
		m.answerPlan(a, PlanYes, "", nil, "")
		return nil
	}
	p := a.Proposal
	m.wiz = NewWizard(*m.newMoon)
	at, why := "", ""
	switch {
	case a.Clash:
		at, why = "name", i18n.Sprintf("a moon named %s exists already; pick another name", p.Name)
	case edit:
		at = "name"
	}
	m.wiz.Prefill(Answers{Name: p.Name, Provider: p.Provider, Purpose: p.Purpose, Tasks: p.Tasks, Role: p.Role, Access: p.Access}, at, why)
	m.wizAsk, m.wizEdit = a, edit
	return nil
}

// wizardDone answers the proposed moon the wizard was opened for.
func (m *Model) wizardDone() {
	a := m.wizAsk
	m.wizAsk = GoalAsk{}
	if a.ID == "" || m.wiz == nil {
		return
	}
	if m.wiz.Cancelled {
		m.answerPlan(a, PlanNo, "the user closed the wizard without creating the moon", nil, "")
		return
	}
	name, ans := m.wiz.Moon().Name, MoonCreated
	if m.wizEdit || name != a.Proposal.Name {
		ans = PlanEdit
	}
	m.answerPlan(a, ans, name, nil, "")
}

// delegateText is a delegation as the orchestrator's chat shows it.
func delegateText(a GoalAsk) string {
	if len(a.Steps) == 0 {
		return ""
	}
	s := a.Steps[0]
	var b strings.Builder
	b.WriteString(i18n.Sprintf("%s asks to delegate step %d of goal %s to @%s: %s", a.Moon, s.N, a.Goal, s.Template, s.Title))
	if a.Changed {
		b.WriteString(" " + i18n.T("(changed from the plan)"))
	}
	if p := oneLine(s.Prompt, 400); p != "" {
		b.WriteString("\n   " + p)
	}
	b.WriteString("\n" + i18n.T("/approve starts the task; /approve-rest also approves the goal's later steps; /reject <text> sends it back with what to change."))
	return b.String()
}

// planText is a plan as the orchestrator's chat shows it.
func planText(a GoalAsk) string {
	var b strings.Builder
	if a.Parent != "" {
		b.WriteString(i18n.Sprintf("%s proposes a plan of %d steps for sub-goal %s › %s:", a.Moon, len(a.Steps), a.Parent, a.Goal))
	} else {
		b.WriteString(i18n.Sprintf("%s proposes a plan of %d steps:", a.Moon, len(a.Steps)))
	}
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
func (m *Model) planTarget() (GoalAsk, bool) {
	if len(m.plans) == 0 {
		return GoalAsk{}, false
	}
	cur := m.currentName()
	for _, w := range m.plans {
		if w.ask.Moon == cur {
			return w.ask, true
		}
	}
	if slices.ContainsFunc(m.merges, func(w waiting) bool { return w.id == cur }) {
		return GoalAsk{}, false
	}
	oldest := m.plans[0].seq
	if len(m.merges) > 0 && m.merges[0].seq < oldest || len(m.props.queue) > 0 && m.props.queue[0].seq < oldest {
		return GoalAsk{}, false
	}
	return m.plans[0].ask, true
}

// answerPlan sends an answer in the background.
func (m *Model) answerPlan(a GoalAsk, answer, note string, steps []PlanStep, edit string) {
	from, g, ctx := m.currentName(), m.goals, m.ctx
	m.after = append(m.after, func() tea.Msg {
		err := g.Answer(ctx, a.ID, answer, note, steps)
		return planDoneMsg{from: from, err: err, text: answeredText(a, answer, note), edit: edit}
	})
}

// answeredText says what an answer to a did.
func answeredText(a GoalAsk, answer, note string) string {
	var text string
	switch {
	case a.Kind == AskMoon && answer == PlanNo:
		text = i18n.Sprintf("moon not created; %s has what you said", a.Moon)
	case a.Kind == AskMoon:
		text = i18n.Sprintf("moon %s created; %s goes on", note, a.Moon)
		if note == "" {
			text = i18n.Sprintf("moon %s created; %s goes on", a.Proposal.Name, a.Moon)
		}
	case a.Kind == AskDelegate && answer == PlanRest:
		text = i18n.Sprintf("step approved, with the rest of goal %s; %s goes on", a.Goal, a.Moon)
	case a.Kind == AskDelegate && answer == PlanYes:
		text = i18n.Sprintf("step approved; %s goes on", a.Moon)
	case a.Kind == AskDelegate:
		text = i18n.Sprintf("step rejected; %s has what you said", a.Moon)
	case answer == PlanYes:
		text = i18n.Sprintf("plan approved: goal %s is stored, and %s goes on", a.Goal, a.Moon)
	case answer == PlanEdit:
		text = i18n.Sprintf("edited plan approved: goal %s is stored, and %s goes on", a.Goal, a.Moon)
	default:
		text = i18n.Sprintf("plan rejected; %s has what you said", a.Moon)
	}
	return text
}

func (m *Model) approvePlan(a GoalAsk, note string) {
	m.planEdit = ""
	if a.Kind == AskMoon {
		if err := m.openMoonWizard(a, false); err != nil {
			m.note(m.currentName(), roleError, err.Error())
		}
		return
	}
	m.answerPlan(a, PlanYes, note, nil, "")
}

func (m *Model) rejectPlan(a GoalAsk, text string) error {
	if strings.TrimSpace(text) == "" {
		return i18n.New("say why, so the orchestrator can do better: /reject <text>")
	}
	m.planEdit = ""
	m.answerPlan(a, PlanNo, text, nil, "")
	return nil
}

// editPlan puts the plan's steps in the prompt, one per line; sending them
// approves the edited plan.
func (m *Model) editPlan(a GoalAsk) error {
	if a.Kind == AskMoon {
		return m.openMoonWizard(a, true)
	}
	if a.Kind == AskDelegate {
		return i18n.New("/edit changes a plan or a group; to change a delegation, /reject it with what to change")
	}
	m.planEdit = a.ID
	m.SelectMoon(a.Moon)
	m.props.prefill = planLines(a.Steps)
	m.note(a.Moon, roleNote, i18n.T("Edit the steps, one per line as `n. template | title | prompt`, and send them. /approve or /reject still answer the plan as it was."))
	return nil
}

// resumeGoal answers /resume g_…: the goal goes on (US-43).
func (m *Model) resumeGoal(args []string) (bool, error) {
	if m.goals == nil || len(args) == 0 || !strings.HasPrefix(args[0], "g_") {
		return false, nil
	}
	budget, rest, err := budgetFlag(args[1:])
	if err == nil && len(rest) > 0 {
		err = i18n.New("usage: /resume g_… [--budget <tokens>]")
	}
	if err != nil {
		return true, err
	}
	id, from, g := args[0], m.currentName(), m.goals
	m.after = append(m.after, func() tea.Msg {
		err := g.Resume(id, budget)
		return planDoneMsg{from: from, err: err, text: i18n.Sprintf("goal %s goes on", id)}
	})
	return true, nil
}

func init() {
	commandInfos["approve-rest"] = commandInfo{"approve the orchestrator's delegation and the rest of its goal", []ArgSpec{{"note", ArgText, true}}}
	registerCommand("approve-rest", "/approve-rest [text]", func(m *Model, args []string) error {
		a, ok := m.planTarget()
		if !ok || a.Kind != AskDelegate {
			return i18n.New("no delegation waits; /approve-rest answers the orchestrator's delegate request")
		}
		m.answerPlan(a, PlanRest, strings.Join(args, " "), nil, "")
		return nil
	})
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
