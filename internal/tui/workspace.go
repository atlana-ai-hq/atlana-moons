package tui

import (
	"fmt"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// The workspace screen (docs/adr/0016-workspace-screen.md) lists the projects
// of a workspace, what waits for the person in them, and their goals. It holds
// one app per project, each on its own connection, and shows the list or one of
// the apps. So what it lists is what that app shows, an answer can only reach
// the app it was given in, and a draft is still there on the way back. The list
// itself answers nothing.

// WorkspacePoll is how often the screen reads the records, and tries again to
// reach a project that it isn't connected to.
const WorkspacePoll = 2 * time.Second

// WorkspaceConfig is what the screen needs. Read and Open may take their time:
// they are called away from the UI loop.
type WorkspaceConfig struct {
	Name     string
	Projects []string
	ASCII    bool
	// Attention and Problem are WithAttention's.
	Attention, Problem string
	Read               func() WorkspaceRecords
	// Open connects to a project. Its options must not have WithAttention.
	Open func(project string) (*WorkspaceSession, error)
}

// WorkspaceSession is a connection to one project.
type WorkspaceSession struct {
	App   *Model
	Done  <-chan struct{} // closed when the connection ends
	Close func()
}

// WorkspaceRecords is what the repositories and the goals' files say.
type WorkspaceRecords struct {
	Branches map[string]string // by project; "" or none when it isn't known
	Goals    []WorkspaceGoal
}

// WorkspaceGoal is a goal that runs, and its steps.
type WorkspaceGoal struct {
	ID, Title, Tokens string
	Done              int
	Steps             []WorkspaceStep
}

// WorkspaceStep is a step as `moons workspace goal` prints it.
type WorkspaceStep struct {
	Name, Project, Moon, Task string
	Tasks                     []string // of an orchestrator's step: Task is its goal
	Status, Why               string
	State                     mission.Status
}

// wsProject is a project of the workspace: its app while it is connected.
type wsProject struct {
	id     string
	gen    int // numbers its connections
	sess   *WorkspaceSession
	err    string // why there is none
	branch string
}

func (p *wsProject) app() *Model {
	if p.sess == nil {
		return nil
	}
	return p.sess.App
}

// Workspace is the root Bubble Tea model of `moons workspace open`.
type Workspace struct {
	cfg           WorkspaceConfig
	places        []*wsProject
	goals         []WorkspaceGoal
	open          int // the project whose app shows, -1 for the list
	width, height int
	key           string // the selected row
	chose         bool   // a key was pressed: the selection stays where it is
	top           int
	help          bool
	notice        string // until the next key
}

type (
	// placeMsg is a message of one project's app. It goes to no other.
	placeMsg struct {
		i, gen int
		msg    tea.Msg
	}
	placeOpenMsg struct {
		i    int
		sess *WorkspaceSession
		err  error
	}
	placeRetryMsg    struct{ i int }
	placeGoneMsg     struct{ i, gen int }
	workspaceReadMsg WorkspaceRecords
)

// NewWorkspace builds the screen. Nothing is connected before Init.
func NewWorkspace(cfg WorkspaceConfig) *Workspace {
	w := &Workspace{cfg: cfg, open: -1, width: 80, height: 24, notice: cfg.Problem}
	setAttention(cfg.Attention)
	for _, id := range cfg.Projects {
		w.places = append(w.places, &wsProject{id: id, err: i18n.T("connecting…")})
	}
	w.settle()
	return w
}

// Init implements tea.Model.
func (w *Workspace) Init() tea.Cmd {
	cmds := []tea.Cmd{w.read(0)}
	for i := range w.places {
		cmds = append(cmds, w.connect(i))
	}
	return tea.Batch(cmds...)
}

func (w *Workspace) read(wait time.Duration) tea.Cmd {
	return tea.Tick(wait, func(time.Time) tea.Msg { return workspaceReadMsg(w.cfg.Read()) })
}

func (w *Workspace) connect(i int) tea.Cmd {
	id, open := w.places[i].id, w.cfg.Open
	return func() tea.Msg {
		s, err := open(id)
		return placeOpenMsg{i: i, sess: s, err: err}
	}
}

func retry(i int) tea.Cmd {
	return tea.Tick(WorkspacePoll, func(time.Time) tea.Msg { return placeRetryMsg{i} })
}

// tag sends what c brings back to the app that asked for it.
func tag(i, gen int, c tea.Cmd) tea.Cmd {
	if c == nil {
		return nil
	}
	return func() tea.Msg {
		switch msg := c().(type) {
		case nil:
			return nil
		case tea.BatchMsg:
			out := make(tea.BatchMsg, 0, len(msg))
			for _, c := range msg {
				if c != nil {
					out = append(out, tag(i, gen, c))
				}
			}
			return out
		default:
			return placeMsg{i: i, gen: gen, msg: msg}
		}
	}
}

// send gives msg to project i's app.
func (w *Workspace) send(i int, msg tea.Msg) tea.Cmd {
	p := w.places[i]
	if p.app() == nil {
		return nil
	}
	_, c := p.app().Update(msg)
	return tag(i, p.gen, c)
}

// Close leaves every project. What runs there goes on.
func (w *Workspace) Close() {
	for _, p := range w.places {
		if p.sess != nil {
			p.sess.Close()
		}
	}
}

// Update implements tea.Model.
func (w *Workspace) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	listed := w.open < 0
	c := w.update(msg)
	if w.open < 0 {
		if gone := w.settle(); gone != "" && listed && w.notice == "" {
			w.notice = i18n.Sprintf("that question in %s doesn't wait any more", gone)
		}
	}
	return w, c
}

func (w *Workspace) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		w.width, w.height, w.top = msg.Width, msg.Height, 0
		var cmds []tea.Cmd
		for i := range w.places {
			cmds = append(cmds, w.send(i, msg))
		}
		return tea.Batch(cmds...)

	case workspaceReadMsg:
		w.goals = msg.Goals
		for _, p := range w.places {
			p.branch = msg.Branches[p.id]
			p.name()
		}
		return w.read(WorkspacePoll)

	case placeRetryMsg:
		return w.connect(msg.i)

	case placeOpenMsg:
		p := w.places[msg.i]
		if msg.err != nil {
			p.err = nameText(msg.err.Error())
			return retry(msg.i)
		}
		p.gen++
		p.sess, p.err = msg.sess, ""
		p.app().hl.mode = w.cfg.Attention
		p.name()
		i, gen, done := msg.i, p.gen, p.sess.Done
		return tea.Batch(tag(i, gen, p.app().Init()), w.send(i, tea.WindowSizeMsg{Width: w.width, Height: w.height}),
			func() tea.Msg { <-done; return placeGoneMsg{i, gen} })

	case placeGoneMsg:
		p := w.places[msg.i]
		if p.sess == nil || p.gen != msg.gen {
			return nil
		}
		p.sess.Close()
		p.sess, p.err = nil, i18n.T("the connection closed")
		if w.open == msg.i {
			w.open = -1
			w.notice = i18n.Sprintf("the connection to %s closed; what its moons were doing isn't known here", p.id)
		}
		return w.connect(msg.i)

	case placeMsg:
		p := w.places[msg.i]
		if p.sess == nil || p.gen != msg.gen {
			return nil
		}
		if _, ok := msg.msg.(tea.QuitMsg); ok { // leaving a project leads here
			p.app().detaching = false
			if w.open == msg.i {
				w.open = -1
			}
			return nil
		}
		return w.send(msg.i, msg.msg)

	case tea.KeyPressMsg:
		if w.open < 0 {
			return w.listKey(msg.String())
		}
		if msg.String() == "esc" && w.places[w.open].app().atRest() {
			w.open = -1
			return nil
		}
	}
	if w.open >= 0 {
		return w.send(w.open, msg)
	}
	return nil
}

// name tells the app which project and branch it shows.
func (p *wsProject) name() {
	if m := p.app(); m != nil {
		if m.place = p.id; p.branch != "" {
			m.place = fmt.Sprintf("%s (%s)", p.id, p.branch)
		}
	}
}

// Row keys of the list. A question's has the number of the connection too: on
// another one, the same ID may be another question.
const (
	keyPlace = "place:"
	keyAsk   = "ask:"
	keyStep  = "step:"
)

func askKey(i, gen int, id string) string { return fmt.Sprintf("%s%d:%d:%s", keyAsk, i, gen, id) }

// askedAt splits askKey again.
func askedAt(key string) (i, gen int, id string, ok bool) {
	rest, ok := strings.CutPrefix(key, keyAsk)
	if !ok {
		return 0, 0, "", false
	}
	parts := strings.SplitN(rest, ":", 3)
	i, _ = strconv.Atoi(parts[0])
	gen, _ = strconv.Atoi(parts[1])
	return i, gen, parts[2], true
}

// settle keeps the selection on a row that exists. When the selected question
// is gone, its project is selected and never another question, so that an
// Enter on its way opens nothing unexpected. It returns that project.
func (w *Workspace) settle() (gone string) {
	rows := w.rows()
	if w.chose && slices.ContainsFunc(rows, func(r shellRow) bool { return r.key != "" && r.key == w.key }) {
		return ""
	}
	if i, _, _, ok := askedAt(w.key); ok && w.chose {
		w.key = keyPlace + strconv.Itoa(i)
		return w.places[i].id
	}
	w.key = ""
	if i := rowIndex(rows, ""); i >= 0 {
		w.key = rows[i].key
	}
	return ""
}

func (w *Workspace) listKey(k string) tea.Cmd {
	w.notice, w.chose = "", true
	switch {
	case k == "ctrl+c" || k == "q" && !w.help:
		return tea.Quit
	case k == "?" || k == "esc" && w.help:
		w.help = !w.help
		return nil
	case w.help:
		return nil
	}
	if key := listKey(w.rows(), &w.key, k); key != "" {
		return w.enter(key)
	}
	return nil
}

// enter opens the project of a row, at the question of that row.
func (w *Workspace) enter(key string) tea.Cmd {
	if i, _, id, ok := askedAt(key); ok {
		return w.openAt(i, id)
	}
	if n, ok := strings.CutPrefix(key, keyPlace); ok {
		i, _ := strconv.Atoi(n)
		return w.openAt(i, "")
	}
	for _, g := range w.goals {
		for _, s := range g.Steps {
			if key != stepKey(g, s) {
				continue
			}
			i := slices.IndexFunc(w.places, func(p *wsProject) bool { return p.id == s.Project })
			if i < 0 {
				return nil
			}
			id := ""
			if m := w.places[i].app(); m != nil && s.Task != "" {
				for _, d := range m.missionState().Decisions {
					if id == "" && (d.Chat == s.Task || d.About == s.Task || slices.Contains(s.Tasks, d.Chat)) {
						id = d.ID
					}
				}
			}
			c := w.openAt(i, id)
			if id == "" && w.open >= 0 && s.Why != "" {
				w.places[i].app().shell.notice = s.Why
			}
			return c
		}
	}
	return nil
}

func (w *Workspace) openAt(i int, decision string) tea.Cmd {
	p := w.places[i]
	if p.app() == nil {
		w.notice = p.id + ": " + p.err
		return nil
	}
	w.open = i
	if decision == "" {
		return nil
	}
	return tag(i, p.gen, p.app().showDecision(decision))
}

// showDecision opens Mission Control at a decision that waits. What was open
// stays under it, with what was typed there.
func (m *Model) showDecision(id string) tea.Cmd {
	s, key := &m.shell, keyDecision+id
	s.on, s.chat = true, false
	m.layout()
	if i := slices.IndexFunc(s.layers, func(l layer) bool { return l.kind == layerPanel && l.key == key }); i >= 0 {
		s.layers = s.layers[:i+1]
	} else {
		m.openDecision(key)
	}
	c := tea.Batch(m.after...)
	m.after = nil
	return c
}

// atRest reports whether Esc has nothing to close in Mission or Fleet.
func (m *Model) atRest() bool { return m.inMission() && m.shell.top() == nil && !m.typing() }

func stepKey(g WorkspaceGoal, s WorkspaceStep) string { return keyStep + g.ID + "/" + s.Name }

// rows is the list.
func (w *Workspace) rows() []shellRow {
	title := func(s string) shellRow { return shellRow{text: " " + toned(toneIdle, s)} }
	idW := 0
	for _, p := range w.places {
		idW = min(max(idW, ansi.StringWidth(p.id)), 24)
	}
	rows := []shellRow{title(i18n.T("Waiting for you"))}
	var projects []shellRow
	n := 0
	for i, p := range w.places {
		name := sized(p.id, idW)
		m := p.app()
		if m == nil {
			projects = append(projects, shellRow{key: keyPlace + strconv.Itoa(i), text: toned(toneIdle, toneIdle.mark()) + " " + name + "  " + i18n.T("not connected")})
			for l := range strings.SplitSeq(ansi.Wrap(p.err, max(w.width-10, 10), ""), "\n") {
				projects = append(projects, shellRow{text: "      " + toned(toneIdle, l)})
			}
			continue
		}
		st := m.missionState()
		for _, d := range st.Decisions {
			n++
			text := toned(toneDecision, toneDecision.mark()) + " " + name + "  " + decisionText(d)
			if more := m.workText(d); more != "" {
				text += " · " + more
			}
			rows = append(rows, shellRow{key: askKey(i, p.gen, d.ID), text: text, fill: m.waitFill()})
		}
		projects = append(projects, shellRow{key: keyPlace + strconv.Itoa(i), text: p.line(st, name)})
	}
	if n == 0 {
		rows = append(rows, shellRow{text: "  " + i18n.T("nothing")})
	}
	rows = append(append(rows, shellRow{}, title(i18n.T("Projects"))), projects...)
	rows = append(rows, shellRow{}, title(i18n.T("Goals")))
	if len(w.goals) == 0 {
		rows = append(rows, shellRow{text: "  " + i18n.T("none runs; start one with: moons workspace goal start <file>")})
	}
	for _, g := range w.goals {
		rows = append(rows, shellRow{text: "  " + nameText(g.Title) + toned(toneIdle, " · "+i18n.Sprintf("%d of %d steps", g.Done, len(g.Steps))+" · "+g.Tokens)})
		for _, s := range g.Steps {
			t := statusTone(s.State)
			text := "  " + toned(t, t.mark()+" ") + nameText(s.Name) + " · " + nameText(s.Project+"/"+s.Moon) + " · " + toned(t, s.Status)
			if s.Why != "" {
				text += toned(toneIdle, " · "+nameText(s.Why))
			}
			rows = append(rows, shellRow{key: stepKey(g, s), text: text})
		}
	}
	return rows
}

// line is a connected project in one row.
func (p *wsProject) line(st mission.State, name string) string {
	t, working := toneIdle, 0
	for _, list := range [][]mission.Agent{st.Orchestrators, st.Templates, st.Watchers, st.Active} {
		for _, a := range list {
			if a.Status == mission.StatusWorking {
				working++
			}
		}
	}
	switch {
	case len(st.Decisions) > 0:
		t = toneDecision
	case working > 0:
		t = toneActive
	}
	parts := []string{i18n.Sprintf("moons: %d", len(st.Orchestrators)+len(st.Templates)+len(st.Watchers)), i18n.Sprintf("working: %d", working)}
	if n := len(st.Decisions); n > 0 {
		parts = append(parts, i18n.Sprintf("waiting for you: %d", n))
	}
	if p.branch != "" {
		parts = append([]string{nameText(p.branch)}, parts...)
	}
	if st.Records == mission.Stale { // its server sends one every few seconds
		t = toneUnknown
		parts = append(parts, i18n.T("not answering; this may be out of date"))
	}
	return toned(t, t.mark()) + " " + name + "  " + strings.Join(parts, " · ")
}

var workspaceHelp = []struct{ keys, does string }{
	{"↑ ↓ PgUp PgDn", "move"},
	{"Enter", "open the project of the row, at its question if it has one"},
	{"?", "this help"},
	{"q Ctrl+C", "leave this screen; what runs goes on"},
	{"", ""},
	{"Esc", "in a project's Mission or Fleet, come back here"},
	{"Ctrl+C", "in a project, come back here from anywhere"},
}

// Render draws the screen as text.
func (w *Workspace) Render() string {
	if w.open >= 0 {
		return w.places[w.open].app().Render()
	}
	rows, n, fill := w.rows(), 0, color.Color(nil)
	for _, r := range rows {
		if strings.HasPrefix(r.key, keyAsk) {
			n, fill = n+1, r.fill
		}
	}
	title := i18n.T("Workspace") + " " + nameText(w.cfg.Name)
	h := max(w.height-2, 0)
	body := listPane(title, rows, w.key, &w.top, w.width, h, !w.help)
	if w.help {
		lines := make([]string, 0, len(workspaceHelp)+2)
		for _, l := range workspaceHelp {
			does := l.does
			if does != "" {
				does = i18n.T(does)
			}
			lines = append(lines, " "+sized(l.keys, 14)+" "+does)
		}
		lines = append(lines, "", toned(toneIdle, " "+i18n.T("This list answers nothing. You answer inside the project.")))
		body = over(body, pane(i18n.T("Keys"), lines, min(78, w.width), min(len(lines)+2, h), true), w.width)
	}
	hint := i18n.T("↑/↓ move · Enter open · ? keys · q leave (what runs goes on)")
	if w.notice != "" {
		hint = w.notice
	}
	out := strings.Join(append(append([]string{headerLine(" MOONS · "+title, " ", n, fill, w.width)}, body...), styleStatus.Render(sized(" "+hint, w.width))), "\n")
	if w.cfg.ASCII {
		out = asciiLines.Replace(out)
	}
	return out
}

// View implements tea.Model.
func (w *Workspace) View() tea.View {
	if w.open >= 0 {
		return w.places[w.open].app().View()
	}
	v := tea.NewView(w.Render())
	v.AltScreen = true
	v.WindowTitle = "moons"
	return v
}
