package tui

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// Mission Control (docs/adr/0009-mission-control-shell.md) is a second view
// of this Model, opened with --ui mission or /ui. It holds view state only:
// what it shows comes from mission.Project, and answering stays in the chats.

// UI names for --ui and /ui.
const (
	UIClassic = "classic"
	UIMission = "mission"
)

// WithUI picks the view the app opens with; anything but UIMission is the
// classic one. ascii draws the shell's own lines in ASCII.
func WithUI(name string, ascii bool) Option {
	return func(m *Model) { m.shell.on, m.shell.ascii = name == UIMission, ascii }
}

// layerKind is something open over the Mission view.
type layerKind int

const (
	layerInspector    layerKind = iota
	layerActivity               // what everyone or one agent did
	layerOutput                 // one row of it
	layerReport                 // a task's last report
	layerGit                    // the Git state of the project or a task
	layerPatch                  // one changed file of it
	layerEvidence               // saved runs, alerts, access and tokens
	layerEvidenceText           // one row of it
	layerHelp
	layerPanel // a decision
)

type layer struct {
	kind  layerKind
	key   string // the inspector's or the panel's row, or whose activity
	top   int    // its first line shown
	focus string // the inspector's button
	panel *panel // the decision, for layerPanel
	act   *activityView
	out   *outputView
	rep   *reportView
	git   *gitView
	patch *patchView
	ev    *evidenceView
	evt   *evidenceText
}

// shell is the view state. Rows are remembered by key, never by place, so a
// list that changes under the person doesn't move the selection to another
// task or decision.
type shell struct {
	on, ascii bool
	chat      bool // Communications is open, else Mission or Fleet
	fleet     bool // Fleet, else Mission
	noSidebar bool
	mainFocus bool // the main pane has the focus, else the sidebar
	expanded  map[string]bool
	sideKey   string
	mainKey   string // of Mission
	fleetKey  string
	sideTop   int
	mainTop   int
	fleetTop  int
	filtering bool // the Fleet filter is open
	filter    string
	layers    []layer // the last one is on top and has the keys
	gen       int     // numbers the reviews and answers asked for
	notice    string  // what became of the last answer, until the next key
	rolesAt   time.Time
}

func init() {
	commandInfos["ui"] = commandInfo{"switch between the classic view and Mission Control", []ArgSpec{{"view", ArgText, true}}}
	registerCommand("ui", "/ui [classic|mission]", func(m *Model, args []string) error {
		on := !m.shell.on
		switch {
		case len(args) == 1 && (args[0] == UIClassic || args[0] == UIMission):
			on = args[0] == UIMission
		case len(args) > 0:
			return usageErr(commands["ui"])
		}
		m.shell.on, m.shell.chat = on, false
		m.askFocus = nil
		m.resumeActivity()
		m.layout()
		return nil
	})
}

// chrome is how many rows the shell takes from the classic screen, which is
// its Communications view.
func (m *Model) chrome() int {
	if m.shell.on {
		return 1
	}
	return 0
}

// inMission reports whether Mission or Fleet is open: no chat there, and no
// text input but the Fleet filter.
func (m *Model) inMission() bool { return m.shell.on && !m.shell.chat }

// missionState is what the views show now.
func (m *Model) missionState() mission.State {
	in := mission.Input{Now: m.now(), Host: m.attached, Pauses: mission.PauseReading{At: m.shell.rolesAt}, Overview: m.overview, GateSeq: m.gateSeq, Answered: m.gateDone}
	for _, mo := range m.moons {
		spec := mo.Spec()
		a := mission.AgentInput{ID: mo.Name(), Kind: mission.KindTemplate, Provider: spec.Provider, Model: spec.Model, Turn: string(mo.State()), Paused: m.roleInfo[mo.Name()].Paused, Last: lastEvent(m.last[mo.Name()])}
		if spec.RoleEnforced() {
			a.Role = string(spec.RoleName())
			switch spec.EffectiveRole() {
			case moonspec.RoleOrchestrator:
				a.Kind = mission.KindOrchestrator
			case moonspec.RoleWatcher:
				a.Kind = mission.KindWatcher
			}
		}
		if t, ok := mo.(taskRun); ok {
			a.Kind, a.Template, a.Task = mission.KindTask, t.TaskOf(), t.TaskStatus()
			a.Facts = FactsOf(mo)
			if h, ok := mo.(interface{ TaskHost() string }); ok {
				a.Host = h.TaskHost()
			}
		}
		in.Agents = append(in.Agents, a)
	}
	add := func(d mission.Decision) { in.Decisions = append(in.Decisions, d) }
	for _, q := range m.queue {
		add(mission.Decision{ID: questionID(q.seq), Kind: mission.DecidePermission, Actor: q.moon, About: toolLabel(q.perm.Tool), Chat: q.moon, Seq: q.seq})
	}
	if p := m.us6.pending; p != nil {
		add(mission.Decision{ID: questionID(m.us6.seq), Kind: mission.DecideScript, Actor: p.Request.Moon, Chat: p.Request.Moon, Seq: m.us6.seq})
	}
	for _, w := range m.merges {
		add(mission.Decision{ID: w.id, Kind: mission.DecideMerge, Actor: m.taskOf(w.id), About: w.id, Chat: w.id, Seq: w.seq})
	}
	kinds := map[string]mission.DecisionKind{AskPlan: mission.DecidePlan, AskDelegate: mission.DecideDelegation, AskMoon: mission.DecideMoon}
	for _, w := range m.plans {
		d := mission.Decision{ID: w.ask.ID, Kind: kinds[w.ask.Kind], Actor: w.ask.Moon, About: w.ask.Goal, Chat: w.ask.Moon, Seq: w.seq}
		if w.ask.Proposal != nil {
			d.About = w.ask.Proposal.Name
		}
		add(d)
	}
	for _, p := range m.props.queue {
		add(mission.Decision{ID: p.p.ID, Kind: mission.DecideGroup, Actor: p.p.From, About: p.p.Topic, Chat: p.ch, Seq: p.seq})
	}
	return mission.Project(in)
}

// openChat opens Communications on a moon, task, channel or group; on the
// chat that was open when there is none by that name.
func (m *Model) openChat(name string) {
	m.shell.chat = true
	selected := m.currentName()
	for i := range len(m.moons) + len(m.channels) + len(m.groupIDs) {
		m.sel = i
		if m.currentName() == name {
			m.selectMoon(i)
			return
		}
	}
	m.keepSelection(selected)
	m.refresh()
}

// top is the layer with the keys; nil when nothing is open.
func (s *shell) top() *layer {
	if len(s.layers) == 0 {
		return nil
	}
	return &s.layers[len(s.layers)-1]
}

// toggle opens a layer on top, or closes it when it is on top already.
func (s *shell) toggle(k layerKind, key string) {
	top := s.top()
	same := top != nil && top.kind == k && top.key == key
	s.layers = slices.DeleteFunc(s.layers, func(l layer) bool { return l.kind == k })
	if !same {
		s.layers = append(s.layers, layer{kind: k, key: key})
	}
}

// shellKey handles a key in the shell; false leaves it to the classic app,
// which is what Communications is. Only a button of the decision panel answers
// anything; no letter does.
func (m *Model) shellKey(msg tea.KeyPressMsg) bool {
	s, k := &m.shell, msg.String()
	s.notice = ""
	if s.chat {
		// The wizard and the / list may use the key themselves.
		if k != "shift+tab" || m.wiz != nil || m.pal.open || m.pal.asking != nil {
			return false
		}
		s.chat, m.askFocus = false, nil
		m.resumeActivity()
		return true
	}
	if m.typing() && m.filterKey(k, msg) {
		return true
	}
	if p := m.writing(); p != nil && m.reasonKey(p, k, msg) {
		return true
	}
	switch k {
	case "ctrl+c":
		return false
	case "?":
		s.toggle(layerHelp, "")
		return true
	case "l":
		m.toggleActivity()
		return true
	case "g":
		m.toggleGit()
		return true
	case "e":
		m.toggleEvidence()
		return true
	case "b":
		s.noSidebar = !s.noSidebar
		return true
	case "c":
		m.openChat(m.currentName())
		return true
	case "m", "f":
		s.show(k == "f")
		return true
	case "/":
		m.openChat(m.currentName())
		if m.ta.Value() == "" {
			m.ta.SetValue("/")
			m.syncPalette()
			m.refresh()
		}
		return true
	}
	if l := s.top(); l != nil {
		m.layerKey(l, k)
		return true
	}
	if k == "s" && s.fleet {
		s.filtering, s.mainFocus = true, true
		return true
	}
	st := m.missionState()
	rows, sel := m.focused(st)
	i := rowIndex(rows, *sel)
	switch k {
	case "tab", "shift+tab":
		s.mainFocus = !s.mainFocus
	case "up":
		i = nextRow(rows, i, -1)
	case "down":
		i = nextRow(rows, i, 1)
	case "pgup":
		for range 10 {
			i = nextRow(rows, i, -1)
		}
	case "pgdown":
		for range 10 {
			i = nextRow(rows, i, 1)
		}
	case "enter":
		if i >= 0 {
			m.openRow(rows[i])
		}
		return true
	default:
		return true // nothing typed here goes anywhere
	}
	if i >= 0 {
		*sel = rows[i].key
	}
	return true
}

// show opens Fleet or Mission, with no filter. The sidebar follows when a view is selected
// there.
func (s *shell) show(fleet bool) {
	s.fleet, s.layers = fleet, nil
	s.filtering, s.filter = false, ""
	if s.sideKey == "" || strings.HasPrefix(s.sideKey, keyView) {
		s.sideKey = keyView + viewMission
		if fleet {
			s.sideKey = keyView + viewFleet
		}
	}
}

// unscroll puts the lists back at their start, for a screen of another size;
// drawing them brings the selected row into view.
func (s *shell) unscroll() {
	s.sideTop, s.mainTop, s.fleetTop = 0, 0, 0
	for _, l := range s.layers {
		if l.git != nil {
			l.git.top = 0
		}
		if l.ev != nil {
			l.ev.top = 0
		}
	}
}

func (m *Model) closeTop() { m.shell.layers = m.shell.layers[:len(m.shell.layers)-1] }

func (m *Model) layerKey(l *layer, k string) {
	if l.panel != nil {
		m.panelKey(l.panel, k)
		return
	}
	if l.act != nil {
		m.activityKey(l.act, k)
		return
	}
	if l.rep != nil {
		m.reportKey(l.rep, k)
		return
	}
	if l.patch != nil {
		m.patchKey(l.patch, k)
		return
	}
	if l.evt != nil {
		m.evidenceTextKey(l.evt, k)
		return
	}
	if l.ev != nil {
		m.evidenceKey(l.ev, k)
		return
	}
	if l.git != nil {
		m.gitKey(l.git, k)
		return
	}
	buttons := m.layerButtons(*l)
	switch k {
	case "esc":
		m.closeTop()
		return
	case "tab", "right", "shift+tab", "left":
		if n := len(buttons); n > 0 {
			step := 1
			if k == "shift+tab" || k == "left" {
				step = n - 1
			}
			l.focus = buttons[(buttonIndex(buttons, l.focus)+step)%n].id
		}
	case "up":
		l.top--
	case "down":
		l.top++
	case "pgup":
		l.top -= 10
	case "pgdown":
		l.top += 10
	case "enter":
		if len(buttons) > 0 {
			m.pressLayer(*l, buttons[buttonIndex(buttons, l.focus)].id)
			return
		}
		if chat := m.layerChat(l.key); chat != "" && l.kind == layerInspector {
			m.openChat(chat)
		}
	}
	// The drawing knows how long the layer is; keep top inside it.
	_, h := m.bodySize()
	l.top = max(min(l.top, len(m.layerLines(*l))-m.layerRoom(*l, h)), 0)
}

// layerButtons are the buttons of an agent's details; none for another layer.
func (m *Model) layerButtons(l layer) []button {
	id, ok := strings.CutPrefix(l.key, keyAgent)
	if l.kind != layerInspector || !ok {
		return nil
	}
	var out []button
	if m.byName(id) != nil {
		out = append(out, button{id: buttonChat, label: i18n.T("Open the chat")})
	}
	if m.activity != nil {
		out = append(out, button{id: buttonActivity, label: i18n.T("Activity")})
	}
	if _, ok := m.byName(id).(taskRun); ok {
		if _, ok := m.tasks.(Reporter); ok {
			out = append(out, button{id: buttonReport, label: i18n.T("Full report")})
		}
		if _, ok := m.tasks.(GitReader); ok {
			out = append(out, button{id: buttonGit, label: i18n.T("Git")})
		}
	}
	return out
}

// buttonIndex is the button with the focus; the first when it is gone.
func buttonIndex(list []button, id string) int {
	return max(slices.IndexFunc(list, func(b button) bool { return b.id == id }), 0)
}

func (m *Model) pressLayer(l layer, button string) {
	id := strings.TrimPrefix(l.key, keyAgent)
	switch button {
	case buttonChat:
		m.openChat(id)
	case buttonActivity:
		m.openActivity(id)
	case buttonReport:
		m.openReport(id)
	case buttonGit:
		m.openGit(id)
	}
}

// layerChat is the chat Enter opens from the details of key; "" for none.
func (m *Model) layerChat(key string) string {
	if id, ok := strings.CutPrefix(key, keyAgent); ok && m.byName(id) != nil {
		return id
	}
	return m.recordChat(key)
}

// focused is the pane with the focus: its rows, selection and scroll.
func (m *Model) focused(st mission.State) ([]shellRow, *string) {
	s := &m.shell
	if s.mainFocus || !m.sidebarShown() {
		if s.fleet {
			rows, _ := m.fleetRows(st)
			return rows, &s.fleetKey
		}
		return m.mainRows(st), &s.mainKey
	}
	return m.sideRows(st), &s.sideKey
}

// openRow is Enter on a row.
func (m *Model) openRow(r shellRow) {
	kind, id, _ := strings.Cut(r.key, ":")
	switch kind + ":" {
	case keyView:
		if id == viewChat {
			m.openChat(m.currentName())
		} else {
			m.shell.show(id == viewFleet)
		}
	case keyGroup:
		if m.shell.expanded == nil {
			m.shell.expanded = map[string]bool{}
		}
		m.shell.expanded[id] = !m.expanded(id)
	case keyDecision:
		m.openDecision(r.key)
	case keyAgent, keyProvider, keyGoal, keyRun, keyAlert, keyBudget:
		m.shell.toggle(layerInspector, r.key)
	}
}

// shellPaste takes pasted text while Mission or Fleet is open: the draft must
// not change out of sight, so only the open filter gets it.
func (m *Model) shellPaste(msg tea.Msg) bool {
	p, ok := msg.(tea.PasteMsg)
	if !ok || !m.inMission() {
		return false
	}
	if m.typing() {
		m.setFilter(m.shell.filter + p.Content)
	}
	if w := m.writing(); w != nil {
		w.reason, _ = w.reason.Update(p)
	}
	return true
}
