package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
)

// What Mission Control knows from the records and the events
// (docs/adr/0010-mission-overview-protocol.md).

// OverviewPoll is how often the app reads the overview.
const OverviewPoll = 2 * time.Second

// WithOverview gives Mission Control the project's records. read may read
// files: it is called away from the UI loop, one call at a time.
func WithOverview(read func() mission.Overview) Option {
	return func(m *Model) { m.readOverview = read }
}

type overviewMsg mission.Overview

func (m *Model) pollOverview(wait time.Duration) tea.Cmd {
	read := m.readOverview
	if read == nil {
		return nil
	}
	if wait == 0 {
		return func() tea.Msg { return overviewMsg(read()) }
	}
	return tea.Tick(wait, func(time.Time) tea.Msg { return overviewMsg(read()) })
}

// onOverview replaces the overview and gives each new gate its place among
// the decisions.
func (m *Model) onOverview(o mission.Overview) tea.Cmd {
	m.overview = o
	seq := map[string]int{}
	for _, r := range o.Runs.Items {
		for _, s := range r.Steps {
			if s.Approval == "" {
				continue
			}
			n, ok := m.gateSeq[s.Approval]
			if !ok {
				m.askSeq++
				n = m.askSeq
			}
			seq[s.Approval] = n
		}
	}
	m.gateSeq = seq
	return m.pollOverview(OverviewPoll)
}

// knowLast takes what the session knows a moon did before this app listened.
func (m *Model) knowLast(mo Moon) {
	if l, ok := mo.(interface{ LastEvent() moon.Last }); ok {
		m.last[mo.Name()] = l.LastEvent()
	}
}

func (m *Model) follow(e moon.Event) {
	if e.At.IsZero() {
		e.At = m.now()
	}
	m.last[e.Moon] = m.last[e.Moon].After(e)
}

func lastEvent(l moon.Last) mission.LastEvent {
	kind := map[moon.EventKind]mission.EventKind{
		moon.EventTurnStart: mission.EventStarted, moon.EventDelta: mission.EventReply,
		moon.EventToolCall: mission.EventToolCall, moon.EventToolResult: mission.EventToolResult, moon.EventPermission: mission.EventQuestion,
		moon.EventTurnDone: mission.EventEnded, moon.EventCancelled: mission.EventEnded, moon.EventError: mission.EventEnded,
	}[l.Kind]
	return mission.LastEvent{Kind: kind, Tool: l.Tool, At: l.At, Seen: l.Seen}
}

// gate is the waiting workflow gate a row or layer key names.
func (m *Model) gate(key string) (mission.Decision, bool) {
	id, ok := strings.CutPrefix(key, keyDecision)
	if !ok {
		return mission.Decision{}, false
	}
	for _, d := range m.missionState().Decisions {
		if d.ID == id && d.Kind == mission.DecideGate {
			return d, true
		}
	}
	return mission.Decision{}, false
}

// gateLines is a gate's question and how to answer it.
func gateLines(d mission.Decision) []string {
	field := func(name, value string) string { return " " + toned(toneIdle, name+": ") + value }
	question := nameText(d.Question)
	if question == "" {
		question = i18n.T("unknown")
	}
	step := nameText(d.Run) + " " + nameText(d.About)
	return []string{
		" " + toned(toneDecision, toneDecision.mark()) + " " + decisionText(d), "",
		field(i18n.T("Question"), question),
		field(i18n.T("Workflow"), nameText(d.Actor)), field(i18n.T("Run"), nameText(d.Run)), "",
		" " + i18n.T("To answer, in a chat:"), " /workflow approve " + step, " /workflow reject " + step + " <why>",
		"", toned(toneIdle, i18n.T("Enter opens the chat")),
	}
}

// goalLines counts the approved steps of each open goal. It never turns them
// into a percentage or calls the work complete.
func goalLines(p mission.Part[mission.GoalView]) []string {
	var out []string
	switch p.Known {
	case mission.Unknown:
		text := i18n.T("Goal progress: unknown")
		if p.Err != "" {
			text += " · " + nameText(p.Err)
		}
		out = append(out, toned(toneUnknown, toneUnknown.mark()+" "+text))
	case mission.Stale:
		out = append(out, toned(toneUnknown, toneUnknown.mark()+" "+i18n.T("Goal progress may be out of date")))
	}
	for _, g := range p.Items {
		if !g.Open() {
			continue
		}
		text := i18n.Sprintf("%d of %d steps approved", g.Approved, len(g.Steps))
		if g.Skipped > 0 {
			text += ", " + i18n.Sprintf("%d skipped", g.Skipped)
		}
		out = append(out, "  "+text+" · "+nameText(g.Request))
	}
	return out
}

// parentText is who delegated a task, by its recorded IDs.
func parentText(a mission.Agent) string {
	parent := nameText(a.Facts.Parent)
	switch {
	case a.Step > 0:
		return i18n.Sprintf("goal %s, step %d", nameText(a.Goal), a.Step)
	case a.Goal != "":
		return i18n.Sprintf("goal %s", nameText(a.Goal))
	case a.Facts.ParentKind == "user":
		return i18n.T("you")
	case a.Facts.ParentKind == "plan":
		return i18n.Sprintf("plan stream %s", parent)
	case a.Facts.ParentKind == "fix":
		return i18n.Sprintf("a fix for task %s", parent)
	case a.Facts.ParentKind == "workflow":
		return i18n.Sprintf("workflow run %s", parent)
	}
	return i18n.T("unknown")
}

func commitText(sha string) string {
	if sha == "" {
		return i18n.T("unknown")
	}
	return nameText(sha[:min(7, len(sha))])
}

// activityText is what a live turn is doing; "" when there is none.
func activityText(a mission.Activity) string {
	text := ""
	switch a.Kind {
	case mission.ActivityNone:
		return ""
	case mission.ActivityUnknown:
		text = i18n.T("unknown")
	case mission.ActivityQuestion:
		text = i18n.T("needs an answer")
	case mission.ActivityTool:
		text = i18n.Sprintf("%s for %s", nameText(toolLabel(a.Tool)), spanText(a.For))
	case mission.ActivityReplying:
		text = i18n.T("replying")
	case mission.ActivityNoOutput:
		text = i18n.T("working, no output yet")
	}
	if a.Quiet > 0 {
		text = fmt.Sprintf("%s · %s", text, i18n.Sprintf("no events for %s", spanText(a.Quiet)))
	}
	return text
}

func spanText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return i18n.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return i18n.Sprintf("%d min", int(d.Minutes()))
	}
	return i18n.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
}
