// Package tui is the moons terminal app (Bubble Tea): a sidebar of moons, the
// selected moon's chat, a prompt and a status bar. Moon events reach the
// model as messages; streamed text is coalesced into at most one chat redraw
// per frame (30 fps).
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Moon is what the TUI needs from a moon (*moon.Moon implements it).
type Moon interface {
	Name() string
	Spec() moonspec.Moon
	State() moon.State
	Usage() provider.Usage
	Send(ctx context.Context, text string) error
	Cancel()
	Events() <-chan moon.Event
}

// Frame is the redraw interval for streamed text.
const Frame = time.Second / 30

const sidebarWidth = 26

// MoonEventMsg carries a moon event into Update.
type MoonEventMsg struct{ Event moon.Event }

type frameMsg struct{}

type role int

const (
	roleUser role = iota
	roleMoon
	roleNote
	roleError
	roleToolCall   // US-5
	roleToolResult // US-5
)

type entry struct {
	role role
	text string
	tool *provider.ToolInfo // roleToolCall, roleToolResult

	// How it was last drawn, and for which width. An entry never changes, so
	// a chat draws each one once, however long it gets.
	drawn  string
	drawnW int
}

type chat struct {
	entries   []entry
	streaming strings.Builder
	live      bool
	flushed   int    // bytes of this turn's reply already shown before a tool call
	backup    string // the backup model that answered the last turn (US-22), "" for the moon's own
}

// Model is the root Bubble Tea model.
type Model struct {
	attached  string // US-16: host of the attached session, "" when local
	detaching bool   // /detach was run
	place     string // in the workspace screen: the project and its branch
	moons     []Moon
	sel       int
	chats     map[string]*chat
	vp        viewport.Model
	ta        textarea.Model
	width     int
	height    int
	dirty     bool
	ticking   bool
	md        *glamour.TermRenderer
	mdW       int
	plain     bool // no markdown rendering (tests)
	ctx       context.Context
	us6       us6State

	bus      Channels // nil: no channels
	channels []moonspec.Channel
	subs     map[string]<-chan bus.ChannelMsg
	feeds    map[string]*feed
	queue    []approval // permission requests, oldest first (US-5)
	askFocus any        // the question that has the keys (ask.go), nil: the prompt has them

	hist        history        // sent prompts, for ↑ and ↓
	grp         Groups         // nil: no groups (US-8)
	usageReport UsageReport    // nil: /usage is off (US-13)
	pal         palette        // the / list and argument prompts (US-12)
	props       proposals      // group proposals waiting for the user (US-14)
	newMoon     *NewMoonConfig // nil: /new is off (US-10)
	wiz         *Wizard        // the /new wizard while it's open
	wizAsk      GoalAsk        // the proposed moon it was opened for (US-44)
	wizEdit     bool           // opened by /edit
	groupLimits group.Limits
	groupIDs    []string
	gviews      map[string]*groupView

	tasks Delegator // nil: /delegate is off (US-38)
	// merges are the tasks whose merge waits (US-40); askSeq orders them
	// with the group proposals.
	merges []waiting
	askSeq int
	// seenSeq is the last one the person was told about, toast how, toastN
	// counts the toasts, waited is what waited after the last message, and
	// cardH the room the chat leaves for its card (attention.go).
	toastN  int
	waited  map[int]bool
	hl      highlight // highlight.go
	seenSeq int
	toast   toast
	cardH   int
	// goals reaches the orchestrator (US-42); plans are the plans waiting
	// for an answer, planEdit the one /edit put in the prompt.
	goals    Goals
	plans    []waitingPlan
	planEdit string
	// autoApprove: the run answers every approval at once (US-41).
	autoApprove bool
	after       []tea.Cmd // commands a slash command started, run after this update

	roles    Roles               // nil: no role badges or /pause (US-30)
	roleInfo map[string]RoleInfo // the last poll

	// Mission Control's data (ADR 0010): what reads the overview, the last
	// one, the order its gates were first seen in, and each moon's last event.
	readOverview func() mission.Overview
	activity     Activity // nil: none is kept
	overview     mission.Overview
	gateSeq      map[string]int
	gateDone     map[string]bool // gates answered here that the last reading still has
	last         map[string]moon.Last
	resumeAsked  string // the watcher-paused moon /resume warned about

	shell shell            // Mission Control's view state (ADR 0009)
	now   func() time.Time // tests replace it
}

// Option changes a new Model.
type Option func(*Model)

// WithContext sets the context moon turns run under.
func WithContext(ctx context.Context) Option { return func(m *Model) { m.ctx = ctx } }

// PlainText turns off markdown rendering (used by golden tests).
func PlainText() Option { return func(m *Model) { m.plain = true } }

// WithAttached marks the TUI as attached to a session on host (US-16).
func WithAttached(host string) Option { return func(m *Model) { m.attached = host } }

// WithAutoApprove says on the status bar that the run answers every
// approval at once (--auto-approve, US-41).
func WithAutoApprove() Option { return func(m *Model) { m.autoApprove = true } }

// New builds the model for the given moons.
func New(moons []Moon, opts ...Option) *Model {
	ta := textarea.New()
	ta.Placeholder = i18n.T("Message the moon · Enter sends · Alt+Enter new line · Esc cancels")
	ta.ShowLineNumbers = false
	ta.Prompt = ""
	ta.SetHeight(3)
	ta.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("alt+enter", "ctrl+j"))
	st := ta.Styles()
	st.Focused.CursorLine = lipgloss.NewStyle() // no grey bar behind the prompt
	st.Focused.Placeholder = styleFaint
	st.Blurred.Placeholder = styleFaint
	ta.SetStyles(st)
	ta.Focus()
	m := &Model{
		moons: moons, chats: map[string]*chat{}, last: map[string]moon.Last{}, vp: viewport.New(), ta: ta,
		width: 80, height: 24, ctx: context.Background(), now: time.Now,
	}
	for _, mo := range moons {
		m.chats[mo.Name()] = &chat{}
		m.knowLast(mo)
	}
	for _, o := range opts {
		o(m)
	}
	m.loadTasks() // US-39: tasks restored or running on the server
	m.loadPlans() // US-42: plans waiting on the server
	m.loadChannels()
	m.askNextProposal() // proposals left waiting by the last run (US-14)
	m.loadGroups()
	m.layout()
	return m
}

func listen(mo Moon) tea.Cmd {
	return func() tea.Msg {
		e, ok := <-mo.Events()
		if !ok {
			return nil
		}
		return MoonEventMsg{Event: e}
	}
}

// Init starts listening to every moon.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{textarea.Blink, m.listenApprovals()}
	for _, mo := range m.moons {
		cmds = append(cmds, listen(mo))
	}
	cmds = append(cmds, m.channelCmds()...)
	if m.grp != nil {
		cmds = append(cmds, listenGroups(m.grp))
	}
	cmds = append(cmds, m.pollRoles(0), m.pollOverview(0), m.listenTasks(), m.listenPlans())
	return tea.Batch(cmds...)
}

func (m *Model) current() Moon {
	if m.sel >= len(m.moons) { // none, or a channel is selected
		return nil
	}
	return m.moons[m.sel]
}

func (m *Model) byName(name string) Moon {
	for _, mo := range m.moons {
		if mo.Name() == name {
			return mo
		}
	}
	return nil
}

func (m *Model) layout() {
	chatW := m.width - sidebarWidth
	if chatW < 20 {
		chatW = 20
	}
	m.ta.SetWidth(chatW - 2)
	vh := m.height - m.chrome() - m.ta.Height() - 2 /* prompt border */ - 1 /* status */ - 2 /* chat border */
	if vh < 3 {
		vh = 3
	}
	atBottom := m.vp.AtBottom()
	m.vp.SetWidth(chatW - 2)
	m.vp.SetHeight(vh)
	if atBottom { // a shorter chat stays at its end; refresh keeps it there
		m.vp.GotoBottom()
	}
	m.refresh()
}

func (m *Model) tick() tea.Cmd {
	if m.ticking {
		return nil
	}
	m.ticking = true
	return tea.Tick(Frame, func(time.Time) tea.Msg { return frameMsg{} })
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.dropEnded()
	next, cmd := m.update(msg)
	if c := m.attend(); c != nil {
		cmd = tea.Batch(cmd, c)
	}
	if len(m.after) > 0 { // work a command started (US-38 /delegate)
		cmd = tea.Batch(append([]tea.Cmd{cmd}, m.after...)...)
		m.after = nil
	}
	return next, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if cmd, ok := m.updateUS6(msg); ok {
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.shell.unscroll()
		m.width, m.height = msg.Width, msg.Height
		m.layout()
		return m, nil

	case MoonEventMsg:
		cmd := m.onEvent(msg.Event)
		next := tea.Cmd(nil)
		if mo := m.byName(msg.Event.Moon); mo != nil {
			next = listen(mo)
		}
		return m, tea.Batch(cmd, next)

	case ChannelPostMsg:
		return m, m.onChannelPost(msg)

	case GroupEventMsg:
		return m, m.onGroupEvent(msg.Event)

	case rolesMsg:
		return m, m.onRoles(msg)

	case overviewMsg:
		return m, m.onOverview(mission.Overview(msg))

	case delegatedMsg:
		return m, m.onDelegated(msg)

	case taskUpdateMsg:
		return m, m.onTaskUpdate(msg.u)

	case taskDoneMsg:
		return m, m.onTaskDone(msg)

	case answeredMsg:
		m.onAnswered(msg)
		return m, nil

	case reportMsg:
		m.onReport(msg)
		return m, nil

	case gitMsg:
		m.onGit(msg)
		return m, nil

	case evidenceMsg:
		m.onEvidence(msg)
		return m, nil

	case activityMsg:
		m.onActivity(msg)
		return m, nil

	case reviewMsg:
		m.onReview(msg)
		return m, nil

	case planUpdateMsg:
		m.onPlan(msg.a)
		m.refresh()
		return m, m.listenPlans()

	case planDoneMsg:
		return m, m.onPlanDone(msg)

	case goalMsg:
		return m, m.onGoal(msg)

	case toastDoneMsg:
		return m, m.toastDone(msg)

	case pulseMsg:
		return m, m.onPulse(msg)

	case toastAgainMsg:
		if msg.n != m.toastN {
			return m, nil
		}
		return m, m.remind()

	case frameMsg:
		m.ticking = false
		if m.dirty {
			m.refresh()
		}
		if c := m.chats[m.currentName()]; c != nil && c.live {
			return m, m.tick()
		}
		return m, nil

	case ApprovalRequestMsg:
		return m, m.onEvent(moon.Event{Moon: msg.Moon, Kind: moon.EventPermission, Perm: msg.Permission})

	case tea.MouseClickMsg:
		if m.inMission() {
			return m, nil
		}
		msg.Y -= m.chrome()
		m.onClick(msg)
		return m, nil

	case tea.MouseWheelMsg:
		if m.inMission() {
			return m, nil
		}
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		return m, cmd

	case tea.KeyPressMsg:
		return m.onKey(msg)
	}
	if m.shellPaste(msg) {
		return m, nil
	}
	var cmd tea.Cmd
	m.ta, cmd = m.ta.Update(msg)
	return m, cmd
}

func (m *Model) currentName() string {
	if c := m.current(); c != nil {
		return c.Name()
	}
	if c, ok := m.currentChannel(); ok {
		return c.Name
	}
	if id, ok := m.currentGroup(); ok {
		return id
	}
	return ""
}

func (m *Model) onKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.shell.on && m.shellKey(msg) {
		return m, nil
	}
	if cmd, ok := m.questionKey(msg.String()); ok {
		return m, cmd
	}
	if m.wiz != nil && msg.String() != "ctrl+c" {
		cmd := m.wiz.Key(msg)
		if m.wiz.Done() {
			m.note(m.currentName(), roleNote, m.wiz.DoneMessage())
			m.wizardDone()
			m.wiz = nil
		}
		m.refresh()
		return m, cmd
	}
	if m.paletteKey(msg.String()) {
		return m, nil
	}
	if m.historyKey(msg.String()) || m.switchKey(msg.String()) {
		return m, nil
	}
	switch msg.String() {
	case "ctrl+c":
		if m.attached != "" {
			// Attached: leave the server's turns and approvals alone.
			return m, tea.Quit
		}
		m.denyAll()
		for _, mo := range m.moons {
			mo.Cancel()
		}
		return m, tea.Quit
	case "esc":
		if c := m.current(); c != nil && (c.State() == moon.Running || c.State() == moon.WaitingApproval) {
			c.Cancel()
		}
		return m, nil
	case "ctrl+n", "ctrl+down":
		m.selectMoon(m.sel + 1)
		return m, nil
	case "ctrl+p", "ctrl+up":
		m.selectMoon(m.sel - 1)
		return m, nil
	case "pgup", "pgdown", "ctrl+u", "ctrl+d":
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		return m, cmd
	case "enter":
		return m, m.send()
	}
	var cmd tea.Cmd
	m.ta, cmd = m.ta.Update(msg)
	if m.pal.asking == nil {
		m.syncPalette()
		m.refresh()
	}
	return m, cmd
}

func (m *Model) selectMoon(i int) {
	n := len(m.moons) + len(m.channels) + len(m.groupIDs)
	if n == 0 {
		return
	}
	m.sel = (i%n + n) % n
	m.askFocus = nil
	m.refresh()
	m.vp.GotoBottom()
}

// SelectMoon selects a moon by name (used by tests and the app).
func (m *Model) SelectMoon(name string) {
	for i, mo := range m.moons {
		if mo.Name() == name {
			m.selectMoon(i)
		}
	}
}

func (m *Model) send() tea.Cmd {
	mo := m.current()
	text := strings.TrimSpace(m.ta.Value())
	if text == "" {
		return nil
	}
	m.hist.remember(text)
	if strings.HasPrefix(text, "/") {
		m.pal.open = false
		if c, err := ParseCommand(text); err == nil {
			if _, ok := commands[c.Name]; ok && m.startAsking(c.Name, c.Args) {
				return nil // asks for the missing arguments (US-12)
			}
		}
		if err := m.runCommand(text); err != nil {
			m.note(m.currentName(), roleError, err.Error())
			return nil
		}
		m.ta.Reset()
		if m.detaching { // /detach (US-16)
			return tea.Quit
		}
		if m.props.prefill != "" { // /edit (US-14)
			m.ta.SetValue(m.props.prefill)
			m.props.prefill = ""
		}
		return nil
	}
	if m.sendPlanEdit(text) { // the steps /edit put in the prompt (US-42)
		return nil
	}
	if c, ok := m.currentChannel(); ok {
		m.postToChannel(c.Name, text)
		return nil
	}
	if id, ok := m.currentGroup(); ok {
		if info, _ := m.grp.Get(id); info.Status == group.Closed || info.Status == group.Failed {
			m.note(id, roleNote, i18n.T("This group is closed; its history is read-only. /summarize retries its summary."))
		} else {
			m.note(id, roleNote, i18n.T("Moons take turns in a group; use /close, /extend or /resume here."))
		}
		return nil
	}
	if mo == nil {
		return nil
	}
	if err := mo.Send(m.ctx, text); err != nil {
		m.note(mo.Name(), roleError, err.Error())
		return nil
	}
	m.ta.Reset()
	return nil
}

func (m *Model) note(name string, r role, text string) {
	if m.channelNote(name, r, text) || m.groupNote(name, r, text) {
		return
	}
	c := m.chats[name]
	if c == nil {
		return
	}
	c.entries = append(c.entries, entry{role: r, text: text})
	if name == m.currentName() {
		m.refresh()
	}
}

func (m *Model) onEvent(e moon.Event) tea.Cmd {
	if f, ok := m.activity.(activityFollower); ok {
		f.Follow(e)
	}
	c := m.chats[e.Moon]
	if c == nil {
		return nil
	}
	visible := e.Moon == m.currentName()
	m.follow(e)
	switch e.Kind {
	case moon.EventTurnDone, moon.EventCancelled, moon.EventError:
		m.dropApprovals(e.Moon) // the turn is over: nothing waits for them
	}
	switch e.Kind {
	case moon.EventToolCall, moon.EventToolResult, moon.EventPermission:
		m.onToolEvent(c, e)
	case moon.EventTurnStart:
		c.entries = append(c.entries, entry{role: roleUser, text: e.Text})
		c.streaming.Reset()
		c.live = true
		c.flushed = 0
	case moon.EventDelta:
		c.streaming.WriteString(e.Text)
		if visible {
			m.dirty = true
			return m.tick()
		}
		return nil
	case moon.EventTurnDone:
		c.backup = ""
		if e.Usage != nil && e.Usage.Backup {
			c.backup = e.Usage.Model
		}
		if t := e.Text[min(c.flushed, len(e.Text)):]; c.flushed == 0 || strings.TrimSpace(t) != "" {
			c.entries = append(c.entries, entry{role: roleMoon, text: t})
		}
		c.streaming.Reset()
		c.live = false
	case moon.EventCancelled:
		if s := c.streaming.String(); s != "" {
			c.entries = append(c.entries, entry{role: roleMoon, text: s})
		}
		c.entries = append(c.entries, entry{role: roleNote, text: i18n.T("cancelled")})
		c.streaming.Reset()
		c.live = false
	case moon.EventCompacted:
		c.entries = append(c.entries, entry{role: roleNote, text: i18n.Sprintf("context compacted: %d older turns summarized", e.Turns)})
	case moon.EventWarning, moon.EventScript:
		c.entries = append(c.entries, entry{role: roleNote, text: e.Text})
	case moon.EventError:
		c.entries = append(c.entries, entry{role: roleError, text: e.Err.Error()})
		c.streaming.Reset()
		c.live = false
	case moon.EventState:
		// The sidebar and status bar read the state at render time.
		m.onBudgetState(c, e)
	}
	if visible {
		m.refresh()
	}
	return nil
}

// The moons palette (the same as the website): main, secondary and
// tertiary accents on a dark navy. Terminals without true color get the
// nearest 256 or 16 colors from lipgloss.
var (
	colorMain   = lipgloss.Color("#7398CD")
	colorSecond = lipgloss.Color("#7b73cd")
	colorThird  = lipgloss.Color("#73c5cd")
	colorMuted  = lipgloss.Color("#8a94ab")
	colorLine   = lipgloss.Color("#3a4a75")
	colorWarn   = lipgloss.Color("#e6c07b")
	colorBad    = lipgloss.Color("#e57b8a")
	colorNavy   = lipgloss.Color("#0b1733")
	colorBar    = lipgloss.Color("#1c2a50")
	colorText   = lipgloss.Color("#edf2fa")

	styleUser    = lipgloss.NewStyle().Bold(true).Foreground(colorThird)
	styleMoon    = lipgloss.NewStyle().Bold(true).Foreground(colorMain)
	styleNote    = lipgloss.NewStyle().Italic(true).Foreground(colorMuted)
	styleError   = lipgloss.NewStyle().Foreground(colorBad)
	styleSel     = lipgloss.NewStyle().Bold(true).Foreground(colorNavy).Background(colorMain)
	styleFaint   = lipgloss.NewStyle().Foreground(colorMuted)
	styleHeading = lipgloss.NewStyle().Bold(true).Foreground(colorSecond)
	styleBorder  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colorLine)
	styleFocus   = styleBorder.BorderForeground(colorSecond)
	styleStatus  = lipgloss.NewStyle().Foreground(colorText).Background(colorBar)
	styleRunning = lipgloss.NewStyle().Foreground(colorThird)
	styleWarn    = lipgloss.NewStyle().Foreground(colorWarn)
)

func (m *Model) markdown(s string) string {
	s = cleanText(s)
	if m.plain {
		return s
	}
	w := m.vp.Width() - 2
	if m.md == nil || m.mdW != w {
		r, err := glamour.NewTermRenderer(glamour.WithStandardStyle("dark"), glamour.WithWordWrap(w))
		if err != nil {
			return s
		}
		m.md, m.mdW = r, w
	}
	out, err := m.md.Render(s)
	if err != nil {
		return s
	}
	return strings.Trim(out, "\n")
}

// drawEntry is an entry of the chat with name, w cells wide.
func (m *Model) drawEntry(name string, e entry, w int) string {
	wrap := lipgloss.NewStyle().Width(w)
	switch e.role {
	case roleUser:
		return styleUser.Render(i18n.T("you")) + "\n" + wrap.Render(cleanText(e.text)) + "\n\n"
	case roleMoon:
		return styleMoon.Render(name) + "\n" + m.markdown(e.text) + "\n\n"
	case roleNote: // wrapped, so a long approval question shows its y/n choices
		return styleNote.Render(wrap.Render("· "+cleanText(e.text))) + "\n\n"
	case roleError:
		return styleError.Render(wrap.Render("✗ "+cleanText(e.text))) + "\n\n"
	case roleToolCall, roleToolResult:
		return renderTool(e, w) + "\n\n"
	}
	return ""
}

// refresh rebuilds the chat content, keeping the view at the bottom unless
// the user scrolled up. While Mission or Fleet covers the chat it does nothing:
// opening the chat draws it.
func (m *Model) refresh() {
	m.dirty = false
	if m.inMission() {
		return
	}
	mo := m.current()
	if c, ok := m.currentChannel(); ok {
		atBottom := m.vp.AtBottom() || m.vp.TotalLineCount() <= m.vp.Height()
		m.setChat(m.channelContent(c))
		if atBottom {
			m.vp.GotoBottom()
		}
		return
	}
	if id, ok := m.currentGroup(); ok {
		atBottom := m.vp.AtBottom() || m.vp.TotalLineCount() <= m.vp.Height()
		m.setChat(m.groupContent(id))
		if atBottom {
			m.vp.GotoBottom()
		}
		return
	}
	if mo == nil {
		m.vp.SetContent(styleFaint.Render(i18n.T("No moons. Create .moons/moons/<name>/moon.yaml and run `moons validate`.")))
		return
	}
	c := m.chats[mo.Name()]
	w := m.vp.Width()
	var b strings.Builder
	for i := range c.entries {
		e := &c.entries[i]
		if e.drawnW != w {
			e.drawn, e.drawnW = m.drawEntry(mo.Name(), *e, w), w
		}
		b.WriteString(e.drawn)
	}
	if c.live {
		b.WriteString(styleMoon.Render(mo.Name()) + "\n" + lipgloss.NewStyle().Width(w).Render(cleanText(c.streaming.String())+"▍") + "\n")
	}
	atBottom := m.vp.AtBottom() || m.vp.TotalLineCount() <= m.vp.Height()
	m.setChat(b.String())
	if atBottom {
		m.vp.GotoBottom()
	}
}

func stateLabel(s moon.State) string {
	switch s {
	case moon.Running:
		return styleRunning.Render("●")
	case moon.Error:
		return styleError.Render("✗")
	case moon.WaitingApproval:
		return styleWarn.Render("?")
	case moon.BudgetExceeded:
		return styleWarn.Render("$")
	default:
		return styleFaint.Render("○")
	}
}

func (m *Model) sidebar(h int) string {
	var b strings.Builder
	b.WriteString(styleHeading.Render(i18n.T("Moons")) + "\n")
	waiting := map[string]bool{}
	for _, d := range m.decisions() {
		waiting[d.Chat] = true
	}
	for i, mo := range m.moons {
		name, badge := mo.Name(), m.badge(mo.Name())
		indent := ""
		if isTask(mo) { // under its moon
			indent = "  "
		}
		// Shorten the plain name: the mark and the badge carry colour codes.
		if room := sidebarWidth - 6 - len(indent) - lipgloss.Width(badge); len([]rune(name)) > room {
			name = string([]rune(name)[:max(room-1, 1)]) + "…"
		}
		if i == m.sel {
			name = styleSel.Render(name)
		}
		line := indent + m.moonMark(mo) + " " + name + badge
		b.WriteString(line + "\n")
		if waiting[mo.Name()] {
			b.WriteString(m.waitLine(indent+"  ", sidebarWidth-2) + "\n")
			continue
		}
		b.WriteString(styleFaint.Render(indent+"  "+m.roleLine(mo)) + "\n")
	}
	b.WriteString(m.channelSidebar())
	b.WriteString(m.groupSidebar())
	b.WriteString("\n" + styleFaint.Render(i18n.T("←/→ switch")+"\n"+i18n.T("ctrl+c quit")))
	return styleBorder.Width(sidebarWidth).Height(h).Render(b.String())
}

func (m *Model) status() string {
	var tag string
	if m.place != "" {
		tag = styleStatus.Render(" " + i18n.Sprintf("project %s", nameText(m.place)) + " ·")
	} else if m.attached != "" {
		tag = styleStatus.Render(" " + i18n.Sprintf("attached to %s", m.attached) + " ·")
	}
	if m.autoApprove {
		tag += styleStatus.Inherit(styleWarn).Render(" "+i18n.T("auto-approve on")) + styleStatus.Render(" ·")
	}
	if tag == "" {
		return m.baseStatus()
	}
	w := m.width
	m.width -= lipgloss.Width(tag)
	s := m.baseStatus()
	m.width = w
	return tag + s
}

func (m *Model) baseStatus() string {
	mo := m.current()
	if c, ok := m.currentChannel(); ok {
		return m.channelStatus(c)
	}
	if id, ok := m.currentGroup(); ok {
		return m.groupStatus(id)
	}
	if mo == nil {
		return styleStatus.Width(m.width).Render(" moons")
	}
	u := mo.Usage()
	prov := mo.Spec().Provider
	if c := m.chats[mo.Name()]; c != nil && c.backup != "" {
		prov += " · " + i18n.Sprintf("%s (fallback)", c.backup)
	}
	state := i18n.T(string(mo.State()))
	if p := m.pauseStatus(mo.Name()); p != "" && mo.State() != moon.Running {
		state = p
	}
	s := fmt.Sprintf(" %s · %s · %s · %s",
		mo.Name(), prov, state,
		i18n.Sprintf("tokens %d in / %d out", u.In, u.Out)) + budgetMeter(mo)
	// One line: a long pause reason or name is cut, not wrapped.
	return styleStatus.Width(m.width).Render(ansi.Truncate(s, m.width, "…"))
}

// Render returns the screen as a string (the View content).
func (m *Model) Render() string {
	if m.shell.on {
		return m.renderShell()
	}
	return m.renderClassic()
}

// renderClassic is the classic screen, and Mission Control's Communications.
func (m *Model) renderClassic() string {
	mainH := m.height - m.chrome() - 1
	chatBox := styleBorder.Width(m.vp.Width() + 2).Render(overlay(m.vp.View(), m.overlayLines(m.vp.Width())))
	style := styleFocus
	if m.asked() != nil {
		style = style.BorderForeground(m.waitBorder())
	}
	prompt := style.Width(m.vp.Width() + 2).Render(m.promptView())
	right := lipgloss.JoinVertical(lipgloss.Left, chatBox, prompt)
	side := m.sidebar(lipgloss.Height(right))
	body := lipgloss.JoinHorizontal(lipgloss.Top, side, right)
	if lipgloss.Height(body) > mainH {
		body = strings.Join(strings.Split(body, "\n")[:mainH], "\n")
	}
	body = strings.Join(m.withToast(strings.Split(body, "\n"), m.width), "\n")
	return body + "\n" + m.status()
}

// View implements tea.Model.
func (m *Model) View() tea.View {
	v := tea.NewView(m.Render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "moons"
	return v
}
