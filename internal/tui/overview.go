package tui

import (
	"fmt"
	"maps"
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
	maps.DeleteFunc(m.gateDone, func(id string, _ bool) bool { return seq[id] == 0 })
	return m.pollOverview(OverviewPoll)
}

// gateAnswered takes a gate off the decisions at once: the records say so only
// at the next reading. A gate that asks again has another ID.
func (m *Model) gateAnswered(id string) {
	if id == "" {
		return
	}
	if m.gateDone == nil {
		m.gateDone = map[string]bool{}
	}
	m.gateDone[id] = true
}

// gateOf is the request ID a run's step waits with; "" when none is known.
func (m *Model) gateOf(run, step string) string {
	for _, r := range m.overview.Runs.Items {
		for _, s := range r.Steps {
			if r.ID == run && s.ID == step {
				return s.Approval
			}
		}
	}
	return ""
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
	if e.At.Before(m.last[e.Moon].Seen) {
		return // from before this terminal attached, to fill the chat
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
	case a.Facts.ParentKind == "workspace_goal":
		return i18n.Sprintf("goal %s of the workspace", parent)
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
	case d >= 48*time.Hour:
		return i18n.Sprintf("%d d", int(d.Hours())/24)
	case int(d.Minutes())%60 == 0:
		return i18n.Sprintf("%d h", int(d.Hours()))
	}
	return i18n.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
}
