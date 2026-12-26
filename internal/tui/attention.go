package tui

import (
	"cmp"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// What waits for the person must be seen without looking for it. A card over
// the end of a chat says what that chat waits for, for as long as it waits; a
// toast says for a moment that something came in elsewhere. Neither takes a
// key: the person may be typing, and an Enter meant for a message must not
// land on an answer.

// toastFor is how long a toast shows.
const toastFor = 8 * time.Second

// toastTick waits for a toast's end; tests put in one that never comes.
var toastTick = tea.Tick

// toast is the newest thing that came in where the person wasn't looking.
type toast struct {
	seq  int // of its decision; 0 for none
	d    mission.Decision
	more int // others that wait
}

type toastDoneMsg struct{ seq int }

// decisions are what waits, but the workflow gates: those come with the
// overview.
func (m *Model) decisions() []mission.Decision {
	var out []mission.Decision
	add := func(d mission.Decision) { out = append(out, d) }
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
		d := mission.Decision{ID: w.ask.ID, Kind: cmp.Or(kinds[w.ask.Kind], mission.DecidePlan), Actor: w.ask.Moon, About: w.ask.Goal, Chat: w.ask.Moon, Seq: w.seq}
		if w.ask.Proposal != nil {
			d.About = w.ask.Proposal.Name
		}
		add(d)
	}
	for _, p := range m.props.queue {
		add(mission.Decision{ID: p.p.ID, Kind: mission.DecideGroup, Actor: p.p.From, About: p.p.Topic, Chat: p.ch, Seq: p.seq})
	}
	return out
}

// waitsHere is the oldest decision of the open chat; nil when none waits.
func (m *Model) waitsHere() *mission.Decision {
	name := m.currentName()
	list := slices.DeleteFunc(m.decisions(), func(d mission.Decision) bool { return d.Chat != name })
	if len(list) == 0 {
		return nil
	}
	d := slices.MinFunc(list, func(a, b mission.Decision) int { return a.Seq - b.Seq })
	return &d
}

// card says over the end of the chat what it waits for: a question, or a
// decision. It is plain lines when the chat is too low for a box.
func (m *Model) card(w int) []string {
	title, lines := i18n.T("Your answer is needed"), []string(nil)
	if q := m.question(); q != nil {
		lines = q.lines
	} else if d := m.waitsHere(); d != nil {
		how := i18n.T("/approve or /reject <what to change>")
		if m.shell.on {
			how = i18n.T("Shift+Tab, then Enter, to look · or /approve")
		}
		what := decisionText(*d)
		if d.Kind == mission.DecideMerge {
			title, what = i18n.T("Ready for your review"), i18n.T("The task stopped here. Nothing is merged yet.")
		}
		lines = []string{fit(what, w), styleNote.Render(fit(how, w))}
	}
	if len(lines) == 0 || len(lines)+3 > m.vp.Height() {
		return lines
	}
	in := make([]string, len(lines))
	for i, l := range lines {
		in[i] = " " + ansi.Truncate(l, max(w-4, 1), "…")
	}
	return box(tokenDecision, toneDecision.mark()+" "+title, in, w, len(in)+2)
}

// cardLines is the card as drawn now. While the person reads further up, a
// decision's leaves the text free: nothing is stopped in its middle.
func (m *Model) cardLines(w int) []string {
	if m.question() == nil && !m.vp.AtBottom() {
		return nil
	}
	return m.card(w)
}

// setChat shows text in the chat, with room under it for the card, so that it
// never covers the end.
func (m *Model) setChat(text string) {
	m.cardH = len(m.card(m.vp.Width()))
	m.vp.SetContent(strings.TrimRight(text, "\n") + strings.Repeat("\n", m.cardH))
}

// attend runs after each message: it makes room for a card that came or went,
// and shows a toast for a decision that came in out of sight.
func (m *Model) attend() tea.Cmd {
	if !m.inMission() && m.cardH != len(m.card(m.vp.Width())) {
		m.refresh()
	}
	if t := m.toast; t.seq > 0 && t.d.Kind != mission.DecideGate &&
		!slices.ContainsFunc(m.decisions(), func(d mission.Decision) bool { return d.Seq == t.seq }) {
		m.toast = toast{} // answered
	}
	if m.askSeq == m.seenSeq {
		return nil
	}
	was := m.seenSeq
	m.seenSeq = m.askSeq
	list := m.missionState().Decisions
	var d mission.Decision
	for _, x := range list {
		if x.Seq > max(was, d.Seq) {
			d = x
		}
	}
	if d.Seq == 0 || !m.inMission() && d.Chat == m.currentName() { // gone already, or its card shows
		return nil
	}
	m.toast = toast{seq: d.Seq, d: d, more: len(list) - 1}
	seq := d.Seq
	return toastTick(toastFor, func(time.Time) tea.Msg { return toastDoneMsg{seq} })
}

// withToast draws the toast on the right of rows. Over a decision
// that is open it doesn't: it could cover what is being approved.
func (m *Model) withToast(rows []string, w int) []string {
	t := m.toast
	if l := m.shell.top(); t.seq == 0 || w < 40 || m.inMission() && l != nil && l.kind == layerPanel {
		return rows
	}
	lines := []string{decisionText(t.d)}
	how := ""
	switch {
	case m.shell.on && m.shell.chat:
		how = m.backText()
	case !m.shell.on && t.d.Chat != "":
		how = i18n.Sprintf("in the chat %s", nameText(t.d.Chat))
	case m.shell.on && m.shell.fleet:
		how = i18n.T("m opens Mission")
	}
	if t.more > 0 {
		more := i18n.Sprintf("%d more waiting", t.more)
		if how != "" {
			more = how + " · " + more
		}
		how = more
	}
	if how != "" {
		lines = append(lines, styleNote.Render(how))
	}
	title := toneDecision.mark() + " " + i18n.T("Your answer is needed")
	bw := ansi.StringWidth(title) + 6
	for _, l := range lines {
		bw = max(bw, ansi.StringWidth(l)+4)
	}
	bw = min(bw, w-4, 60)
	for i, l := range lines {
		lines[i] = " " + ansi.Truncate(l, bw-4, "…")
	}
	y := 1
	if m.inMission() { // the decisions are at the top
		y = max(len(rows)-len(lines)-3, 0)
	}
	return place(rows, box(tokenDecision, title, lines, bw, len(lines)+2), w-bw-1, y, w)
}

// target is the decision Mission opens on from the open chat: the one that
// waits there, unless a decision was left open.
func (m *Model) target() *mission.Decision {
	if l := m.shell.top(); l != nil && l.panel != nil {
		return nil
	}
	return m.waitsHere()
}

// backText says where Shift+Tab goes from Communications.
func (m *Model) backText() string {
	if m.shell.fleet && m.target() == nil {
		return i18n.T("Shift+Tab Fleet")
	}
	return i18n.T("Shift+Tab Mission")
}

// backToMission leaves Communications for what was open before it, or for
// Mission on the decision that waits in the chat. Mission itself selects its
// first decision when the sidebar had the focus.
func (m *Model) backToMission() {
	s, d := &m.shell, m.target()
	s.chat, m.askFocus = false, nil
	if d != nil {
		s.show(false)
	} else if list := m.missionState().Decisions; !s.fleet && s.top() == nil && !s.mainFocus && len(list) > 0 {
		d = &list[0]
	}
	if d != nil {
		s.mainFocus, s.mainKey = true, keyDecision+d.ID
	}
}
