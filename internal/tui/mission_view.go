package tui

import (
	"strconv"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// The Mission view: what waits for you, then the goals, the tasks, the
// workflow runs, the budget and the alerts.

// How many finished goals and alerts the view lists; the details of the rest
// are a command away.
const (
	missionEnded  = 3
	missionAlerts = 3
)

func (m *Model) mainRows(st mission.State) []shellRow {
	var rows []shellRow
	line := func(t tone, s string) { rows = append(rows, shellRow{text: toned(t, t.mark()+" "+s)}) }
	faint := func(s string) { rows = append(rows, shellRow{text: toned(toneIdle, "  "+s)}) }
	head := func(s string) {
		if len(rows) > 0 {
			rows = append(rows, shellRow{})
		}
		rows = append(rows, shellRow{text: styleHeading.Render(s)})
	}
	// unread says that some records of a part couldn't be read, and why.
	unread := func(k mission.Known, err string) {
		if k == mission.Unknown {
			s := i18n.T("unknown")
			if err != "" {
				s += " · " + nameText(err)
			}
			line(toneUnknown, s)
		}
	}

	if st.Records == mission.Stale {
		line(toneUnknown, i18n.Sprintf("Goals, workflows, budget and alerts may be out of date (%s)", m.agoText(st.ReadAt)))
	}
	head(i18n.T("Next decision"))
	if len(st.Decisions) == 0 {
		faint(i18n.T("No decision is listed."))
	}
	for i, d := range st.Decisions {
		if i == 1 {
			head(i18n.T("Also waiting"))
		}
		rows = append(rows, shellRow{key: keyDecision + d.ID, chat: d.Chat, text: toned(toneDecision, toneDecision.mark()) + " " + decisionText(d)})
	}
	if st.Runs.Known != mission.Current { // no gate listed doesn't mean that none waits
		line(toneUnknown, i18n.T("Workflow gates may be missing: /workflow"))
	}

	if goals, older := shownGoals(st.Goals); len(goals) > 0 || st.Records != mission.Unknown && st.Goals.Known == mission.Unknown {
		head(i18n.T("Goals"))
		unread(st.Goals.Known, st.Goals.Err)
		for _, g := range goals {
			text := stateLine(g.Status) + " · " + nameText(g.Request) // the name first: a narrow pane cuts the end
			if !g.Open() {
				rows = append(rows, shellRow{key: keyGoal + g.ID, text: text + " · " + stepsText(g)})
				continue
			}
			rows = append(rows, shellRow{key: keyGoal + g.ID, text: text})
			faint("  " + stepsText(g))
			if g.Status == string(goal.Running) {
				for _, s := range currentSteps(g) {
					faint("  " + s)
				}
			}
		}
		if older > 0 {
			faint(i18n.Sprintf("%d older not shown", older))
		}
	}

	head(i18n.T("Tasks"))
	if len(st.Active) == 0 {
		faint(i18n.T("No task is open."))
	}
	for _, a := range st.Active {
		text := statusLine(a.Status) + " · " + nameText(a.ID) + " · " + nameText(a.Template)
		if a.Activity.Kind != mission.ActivityQuestion { // the status says that
			if s := activityText(a.Activity); s != "" {
				text += " · " + s
			}
		}
		rows = append(rows, shellRow{key: keyAgent + a.ID, text: text})
	}

	var runs []mission.Run
	for _, r := range st.Runs.Items {
		if r.Status == "running" || r.Status == "waiting" {
			runs = append(runs, r)
		}
	}
	if len(runs) > 0 || st.Records != mission.Unknown && st.Runs.Known == mission.Unknown {
		head(i18n.T("Workflows"))
		unread(st.Runs.Known, st.Runs.Err)
		for _, r := range runs {
			rows = append(rows, shellRow{key: keyRun + r.ID, text: runLine(r)})
		}
	}

	if st.Records == mission.Unknown { // said once, not for each part
		rows = append(rows, shellRow{})
		line(toneUnknown, i18n.T("Goals, workflows, budget and alerts: unknown"))
		return rows
	}
	head(i18n.T("Budget"))
	if st.Budget.Known == mission.Unknown {
		line(toneUnknown, i18n.T("unknown"))
	} else {
		t, why := budgetTone(st.Budget.Value)
		text := toned(t, t.mark()) + " " + tokensUsed(st.Budget.Value) + " · " + callsUsed(st.Budget.Value)
		if why != "" {
			text = toned(t, t.mark()+" "+why) + " · " + tokensUsed(st.Budget.Value) + " · " + callsUsed(st.Budget.Value)
		}
		rows = append(rows, shellRow{key: keyBudget, text: text})
	}
	if n := len(st.Alerts.Items); n > 0 || st.Alerts.Known == mission.Unknown {
		head(i18n.T("Alerts"))
		unread(st.Alerts.Known, st.Alerts.Err)
		for i := n - 1; i >= max(n-missionAlerts, 0); i-- { // newest first
			a := st.Alerts.Items[i]
			t := severityTone(a.Severity)
			rows = append(rows, shellRow{key: keyAlert + a.ID, text: toned(t, t.mark()+" "+severityText(a.Severity)) + " · " + nameText(a.Moon) + " · " + m.agoText(a.At) + " · " + nameText(a.Summary)})
		}
		if n > missionAlerts {
			faint(i18n.Sprintf("%d older: /alerts", n-missionAlerts))
		}
	}
	return rows
}

// shownGoals is every open goal, then the newest ones that ended, and how
// many were left out.
func shownGoals(p mission.Part[mission.GoalView]) (out []mission.GoalView, older int) {
	var ended []mission.GoalView
	for _, g := range p.Items {
		if g.Open() {
			out = append(out, g)
		} else {
			ended = append(ended, g)
		}
	}
	older = p.More + max(len(ended)-missionEnded, 0)
	for i := len(ended) - 1; i >= max(len(ended)-missionEnded, 0); i-- {
		out = append(out, ended[i])
	}
	return out, older
}

// stepsText counts steps. It never makes a percentage of them, and a goal
// that is done only says that its registered steps are approved.
func stepsText(g mission.GoalView) string {
	n := len(g.Steps)
	switch {
	case n == 0:
		return i18n.T("no steps yet")
	case g.Status == string(goal.Done) && g.Approved == n:
		return i18n.T("all registered steps approved")
	}
	s := i18n.Sprintf("%d of %d steps approved", g.Approved, n)
	if g.Skipped > 0 {
		s += ", " + i18n.Sprintf("%d skipped", g.Skipped)
	}
	return s
}

// currentSteps names the steps at work, else the next one.
func currentSteps(g mission.GoalView) []string {
	var out []string
	next := ""
	for _, s := range g.Steps {
		switch s.Status {
		case string(goal.Delegated):
			who := s.Task
			if who == "" {
				who = s.Goal
			}
			text := i18n.Sprintf("now: step %d %s", s.N, nameText(s.Title))
			if who != "" {
				text += " · " + nameText(who)
			}
			out = append(out, text)
		case string(goal.Planned):
			if next == "" {
				next = i18n.Sprintf("next: step %d %s", s.N, nameText(s.Title))
			}
		}
	}
	if len(out) == 0 && next != "" {
		out = append(out, next)
	}
	return out
}

func runLine(r mission.Run) string {
	done := 0
	for _, s := range r.Steps {
		if s.Status == "done" {
			done++
		}
	}
	return stateLine(r.Status) + " · " + nameText(r.Workflow) + " · " + i18n.Sprintf("%d of %d steps done", done, len(r.Steps))
}

// stateLine is the status of a goal, a workflow run or a step of one.
func stateLine(s string) string {
	t, text := toneUnknown, i18n.T("unknown")
	switch s {
	case "proposed":
		t, text = toneDecision, i18n.T("proposed")
	case "running":
		t, text = toneActive, i18n.T("running")
	case "delegated":
		t, text = toneActive, i18n.T("delegated")
	case "waiting":
		t, text = toneDecision, i18n.T("waiting")
	case "done":
		t, text = toneDone, i18n.T("done")
	case "stopped":
		t, text = toneCritical, i18n.T("stopped")
	case "failed":
		t, text = toneCritical, i18n.T("failed")
	case "blocked":
		t, text = toneCritical, i18n.T("blocked")
	case "planned":
		t, text = toneIdle, i18n.T("planned")
	case "pending":
		t, text = toneIdle, i18n.T("pending")
	case "skipped":
		t, text = toneIdle, i18n.T("skipped")
	case "cancelled":
		t, text = toneIdle, i18n.T("cancelled")
	}
	return toned(t, t.mark()+" "+text)
}

func budgetTone(b mission.Budget) (tone, string) {
	switch {
	case b.Stopped:
		return toneCritical, i18n.T("stopped after repeated rate limits")
	case b.MaxTokens > 0 && b.Tokens >= b.MaxTokens || b.MaxCalls > 0 && b.Calls >= b.MaxCalls:
		return toneCritical, i18n.T("limit reached")
	}
	return toneIdle, ""
}

func tokensUsed(b mission.Budget) string {
	if b.MaxTokens > 0 {
		return i18n.Sprintf("%s of %s tokens", countText(b.Tokens), countText(b.MaxTokens))
	}
	return i18n.Sprintf("%s tokens, no limit", countText(b.Tokens))
}

func callsUsed(b mission.Budget) string {
	if b.MaxCalls > 0 {
		return i18n.Sprintf("%d of %d calls", b.Calls, b.MaxCalls)
	}
	return i18n.Sprintf("%d calls, no limit", b.Calls)
}

// countText is a count in a few cells, rounded down.
func countText(n int) string {
	for _, u := range []struct {
		size int
		name string
	}{{1_000_000, "M"}, {1_000, "k"}} {
		if n < 10*u.size {
			continue
		}
		return strconv.Itoa(n/u.size) + u.name
	}
	return strconv.Itoa(n)
}

func severityTone(s string) tone {
	switch s {
	case "high":
		return toneCritical
	case "medium":
		return toneDecision
	case "low":
		return toneIdle
	}
	return toneUnknown
}

func severityText(s string) string {
	switch s {
	case "high":
		return i18n.T("high")
	case "medium":
		return i18n.T("medium")
	case "low":
		return i18n.T("low")
	}
	return i18n.T("unknown")
}

func (m *Model) agoText(at time.Time) string {
	if at.IsZero() {
		return i18n.T("unknown")
	}
	return i18n.Sprintf("%s ago", spanText(max(m.now().Sub(at), 0)))
}

// recordLines is what is known about a goal, a workflow run, an alert or the
// budget; nil for another kind of row, or one that is gone.
func (m *Model) recordLines(st mission.State, kind, id string) []string {
	field := func(name, value string) string { return " " + toned(toneIdle, name+": ") + value }
	switch kind {
	case keyGoal:
		for _, g := range st.Goals.Items {
			if g.ID == id {
				return m.goalDetails(st, g, field)
			}
		}
	case keyRun:
		for _, r := range st.Runs.Items {
			if r.ID == id {
				return m.runDetails(r, field)
			}
		}
	case keyAlert:
		for _, a := range st.Alerts.Items {
			if a.ID != id {
				continue
			}
			t := severityTone(a.Severity)
			out := []string{" " + toned(t, t.mark()) + " " + nameText(a.Summary), "",
				field(i18n.T("Severity"), severityText(a.Severity)), field(i18n.T("Rule"), nameText(a.Rule)),
				field(i18n.T("Moon"), nameText(a.Moon)), field(i18n.T("When"), m.agoText(a.At))}
			if a.Task != "" {
				out = append(out, " "+i18n.Sprintf("task %s", nameText(a.Task)))
			}
			if a.Action != "" {
				out = append(out, field(i18n.T("What moons did"), nameText(a.Action)))
			}
			return m.chatHint(out, keyAlert+id)
		}
	case keyBudget:
		if st.Budget.Known == mission.Unknown {
			return nil
		}
		b := st.Budget.Value
		out := []string{" " + i18n.T("Budget"), ""}
		if t, why := budgetTone(b); why != "" {
			out = append(out, " "+toned(t, t.mark()+" "+why))
			if b.Reason != "" {
				out = append(out, " "+nameText(b.Reason))
			}
		}
		out = append(out, " "+tokensUsed(b), " "+callsUsed(b))
		if b.Estimated > 0 {
			out = append(out, " "+i18n.Sprintf("%s of the tokens are estimates", countText(b.Estimated)))
		}
		return append(out, "", " "+i18n.T("To change it, in a chat: /budget project"))
	}
	return nil
}

func (m *Model) goalDetails(st mission.State, g mission.GoalView, field func(name, value string) string) []string {
	out := []string{" " + nameText(g.ID), " " + stateLine(g.Status) + " · " + stepsText(g), "", field(i18n.T("Request"), nameText(g.Request)), field(i18n.T("Orchestrator"), nameText(g.Orchestrator))}
	if g.Status == string(goal.Stopped) {
		why := i18n.T("repeated failures")
		switch g.StopReason {
		case goal.StopBudget:
			why = i18n.T("its token budget ran out")
		case goal.StopParent:
			why = i18n.T("its parent goal stopped")
		}
		out = append(out, field(i18n.T("Why it stopped"), why))
	}
	out = append(out, " "+tokensUsed(mission.Budget{Tokens: g.Spent, MaxTokens: g.Budget}))
	if g.Parent != "" {
		out = append(out, field(i18n.T("Part of"), i18n.Sprintf("goal %s, step %d", nameText(g.Parent), g.ParentStep)))
	}
	if len(g.Steps) > 0 {
		out = append(out, "", " "+i18n.T("Steps"))
	}
	for _, s := range g.Steps {
		text := " " + strconv.Itoa(s.N) + " " + stateLine(s.Status) + " · " + nameText(s.Title) + " · " + nameText(s.Moon)
		if s.Task != "" {
			text += " · " + nameText(s.Task)
			if a, ok := st.Agent(s.Task); ok && s.Status == string(goal.Delegated) {
				text += " " + statusText(a.Status)
			}
		}
		if s.Goal != "" {
			text += " · " + i18n.Sprintf("goal %s", nameText(s.Goal))
		}
		if s.Failures > 0 {
			text += " · " + i18n.Sprintf("failed %d×", s.Failures)
		}
		out = append(out, text)
	}
	return m.chatHint(out, keyGoal+g.ID)
}

func (m *Model) runDetails(r mission.Run, field func(name, value string) string) []string {
	out := []string{" " + runLine(r), "", field(i18n.T("Run"), nameText(r.ID)), "", " " + i18n.T("Steps")}
	for _, s := range r.Steps {
		text := " " + stateLine(s.Status) + " · " + nameText(s.ID)
		for _, extra := range []string{s.Task, s.Code, s.Note, s.Question} {
			if extra != "" {
				text += " · " + nameText(extra)
			}
		}
		out = append(out, text)
	}
	return m.chatHint(out, keyRun+r.ID)
}

func (m *Model) chatHint(lines []string, key string) []string {
	if m.recordChat(key) == "" {
		return lines
	}
	return append(lines, "", toned(toneIdle, i18n.T("Enter opens the chat")))
}

// recordChat is the chat a goal, run or alert belongs to; "" when there is
// none, or it is gone.
func (m *Model) recordChat(key string) string {
	kind, id, _ := strings.Cut(key, ":")
	chat := ""
	switch kind + ":" {
	case keyGoal:
		for _, g := range m.overview.Goals.Items {
			if g.ID == id {
				chat = g.Orchestrator
			}
		}
	case keyRun:
		for _, r := range m.overview.Runs.Items {
			if r.ID == id {
				chat = r.Chat
			}
		}
	case keyAlert:
		for _, a := range m.overview.Alerts.Items {
			if a.ID == id {
				chat = a.Moon
				if m.byName(a.Task) != nil {
					chat = a.Task
				}
			}
		}
	}
	if m.byName(chat) == nil {
		return ""
	}
	return chat
}
