package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// Groups is what the TUI needs from the group manager (*group.Manager).
type Groups interface {
	Open(ctx context.Context, s group.Spec) (group.Info, error)
	Close(id string, reason group.CloseReason) error
	Extend(ctx context.Context, id string, turns, tokens int) error
	Resume(ctx context.Context, id string) error
	List() []group.Info
	Get(id string) (group.Info, bool)
	Transcript(id string) []group.Turn
	Events() <-chan group.Event
	SummarizeGroup(ctx context.Context, id string) error
}

// groupByTopic finds a group by id or by its topic (newest first).
func (m *Model) groupByTopic(q string) (string, bool) {
	for i := len(m.groupIDs) - 1; i >= 0; i-- {
		id := m.groupIDs[i]
		if info, _ := m.grp.Get(id); id == q || strings.EqualFold(info.Topic, q) {
			return id, true
		}
	}
	return "", false
}

// GroupEventMsg carries a group event into Update.
type GroupEventMsg struct{ group.Event }

// WithGroups shows groups in the sidebar, under the channels. limits are the
// defaults for /group (moons.yaml defaults.group).
func WithGroups(g Groups, limits group.Limits) Option {
	return func(m *Model) { m.grp, m.groupLimits = g, limits }
}

// groupView is a group's live state in the TUI.
type groupView struct {
	notes     []feedItem // local notes and errors, shown after the turns
	speaking  string     // the member whose reply is streaming
	streaming strings.Builder
}

func init() {
	registerCommand("group", `/group "<topic>" @moon @moon [#channel] [--max-turns N] [--max-tokens N]`, func(m *Model, args []string) error {
		if m.grp == nil {
			return i18n.New("groups aren't available")
		}
		spec, err := parseGroup(args, m.groupLimits)
		if err != nil {
			return err
		}
		info, err := m.grp.Open(m.ctx, spec)
		if err != nil {
			return err
		}
		m.groupOpened()
		m.addGroup(info.ID)
		m.selectGroup(info.ID)
		return nil
	})
	registerCommand("close", "/close", func(m *Model, args []string) error {
		id, err := m.groupArg(args, 0)
		if err != nil {
			return err
		}
		return m.grp.Close(id, group.ReasonUser)
	})
	registerCommand("extend", "/extend [turns]", func(m *Model, args []string) error {
		id, err := m.groupArg(args, 1)
		if err != nil {
			return err
		}
		n := m.groupLimits.MaxTurns
		if n <= 0 {
			n = 4
		}
		if len(args) == 1 {
			if n, err = strconv.Atoi(args[0]); err != nil || n <= 0 {
				return usageErr(commands["extend"])
			}
		}
		info, _ := m.grp.Get(id)
		tokens := 0
		if info.Limits.MaxTokens > 0 && info.Limits.MaxTurns > 0 {
			// raise the token limit in step with the turns
			tokens = info.Limits.MaxTokens * n / info.Limits.MaxTurns
		} else if info.Limits.MaxTokens > 0 {
			tokens = info.Limits.MaxTokens / 2
		}
		if info.BudgetMoon != "" {
			if err := m.raiseForGroup(info.BudgetMoon); err != nil {
				return err
			}
		}
		return m.grp.Extend(m.ctx, id, n, tokens)
	})
	registerCommand("summarize", "/summarize [topic]", func(m *Model, args []string) error {
		if m.grp == nil {
			return i18n.New("groups aren't available")
		}
		id, ok := m.currentGroup()
		if len(args) > 0 {
			id, ok = m.groupByTopic(strings.Join(args, " "))
		}
		if !ok {
			return i18n.New("select a group first")
		}
		m.note(id, roleNote, i18n.T("Writing the decision summary…"))
		g, ctx := m.grp, m.ctx
		go func() { _ = g.SummarizeGroup(ctx, id) }() // the result arrives as a group event
		return nil
	})
}

// resumeGroup is /resume in a group view; elsewhere /resume is for moons (US-30).
func resumeGroup(m *Model, args []string) error {
	id, err := m.groupArg(args, 0)
	if err != nil {
		return err
	}
	return m.grp.Resume(m.ctx, id)
}

// groupArg returns the selected group, checking the argument count.
func (m *Model) groupArg(args []string, maxArgs int) (string, error) {
	id, ok := m.currentGroup()
	if !ok {
		return "", i18n.New("select a group first")
	}
	if len(args) > maxArgs {
		return "", i18n.New("too many arguments")
	}
	return id, nil
}

// parseGroup reads /group arguments.
func parseGroup(args []string, defaults group.Limits) (group.Spec, error) {
	s := group.Spec{Limits: defaults}
	usage := usageErr(commands["group"])
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--max-turns" || a == "--max-tokens":
			if i+1 >= len(args) {
				return s, usage
			}
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n <= 0 {
				return s, usage
			}
			if a == "--max-turns" {
				s.Limits.MaxTurns = n
			} else {
				s.Limits.MaxTokens = n
			}
			i++
		case strings.HasPrefix(a, "@"):
			s.Members = append(s.Members, strings.TrimPrefix(a, "@"))
		case strings.HasPrefix(a, "#"):
			if s.Channel != "" {
				return s, usage
			}
			s.Channel = a
		case strings.HasPrefix(a, "--"):
			return s, usage
		default:
			if s.Topic != "" {
				return s, usage
			}
			s.Topic = a
		}
	}
	if s.Topic == "" || len(s.Members) < 2 {
		return s, usage
	}
	return s, nil
}

// loadGroups lists the groups the manager already knows (oldest first).
func (m *Model) loadGroups() {
	if m.grp == nil {
		return
	}
	m.gviews = map[string]*groupView{}
	list := m.grp.List()
	for i := len(list) - 1; i >= 0; i-- {
		m.addGroup(list[i].ID)
	}
}

func (m *Model) addGroup(id string) {
	if m.gviews == nil {
		m.gviews = map[string]*groupView{}
	}
	if _, ok := m.gviews[id]; ok {
		return
	}
	m.gviews[id] = &groupView{}
	m.groupIDs = append(m.groupIDs, id)
}

func listenGroups(g Groups) tea.Cmd {
	if g == nil {
		return nil
	}
	return func() tea.Msg {
		e, ok := <-g.Events()
		if !ok {
			return nil
		}
		return GroupEventMsg{e}
	}
}

func (m *Model) onGroupEvent(e group.Event) tea.Cmd {
	m.addGroup(e.Group)
	v := m.gviews[e.Group]
	switch e.Kind {
	case group.EventTurnStart:
		v.speaking = e.From
		v.streaming.Reset()
	case group.EventDelta:
		v.streaming.WriteString(e.Text)
	case group.EventTurn:
		v.speaking = ""
		v.streaming.Reset()
	}
	var frame tea.Cmd
	if id, ok := m.currentGroup(); ok && id == e.Group {
		if e.Kind == group.EventDelta {
			m.dirty = true
			frame = m.tick()
		} else {
			m.refresh()
		}
	}
	return tea.Batch(frame, listenGroups(m.grp))
}

// currentGroup returns the selected group's id.
func (m *Model) currentGroup() (string, bool) {
	i := m.sel - len(m.moons) - len(m.channels)
	if i < 0 || i >= len(m.groupIDs) {
		return "", false
	}
	return m.groupIDs[i], true
}

func (m *Model) selectGroup(id string) bool {
	for i, g := range m.groupIDs {
		if g == id {
			m.selectMoon(len(m.moons) + len(m.channels) + i)
			return true
		}
	}
	return false
}

// SelectGroup selects a group by id (used by tests).
func (m *Model) SelectGroup(id string) { m.selectGroup(id) }

// groupNote adds a note to a group's view; false if id isn't a group.
func (m *Model) groupNote(id string, r role, text string) bool {
	v := m.gviews[id]
	if v == nil {
		return false
	}
	v.notes = append(v.notes, feedItem{role: r, text: text})
	if cur, ok := m.currentGroup(); ok && cur == id {
		m.refresh()
	}
	return true
}

func statusLabel(info group.Info) string {
	switch {
	case info.Status == group.Open && info.AtLimit && info.BudgetMoon != "":
		return i18n.Sprintf("%s's budget reached", info.BudgetMoon)
	case info.Status == group.Open && info.AtLimit:
		return i18n.T("limit reached")
	case info.Status == group.Open && info.Paused:
		return i18n.T("open (paused)")
	default:
		return i18n.T(string(info.Status))
	}
}

// counter is "turn 3/12 · tokens 1200/200000" (no limit: no "/n").
func counter(info group.Info) string {
	lim := func(n int) string {
		if n <= 0 {
			return ""
		}
		return "/" + strconv.Itoa(n)
	}
	return i18n.Sprintf("turn %d%s · tokens %d%s", info.Turns, lim(info.Limits.MaxTurns),
		info.Usage.In+info.Usage.Out, lim(info.Limits.MaxTokens))
}

func (m *Model) groupContent(id string) string {
	info, _ := m.grp.Get(id)
	v := m.gviews[id]
	wrap := lipgloss.NewStyle().Width(m.vp.Width())
	noteWrap := lipgloss.NewStyle().Width(max(m.vp.Width()-2, 10)) // after "· "
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Render(wrap.Render(cleanText(info.Topic))) + "\n")
	head := i18n.Sprintf("members: %s", strings.Join(info.Members, ", "))
	if info.Channel != "" {
		head += " · " + info.Channel
	}
	b.WriteString(styleFaint.Render(wrap.Render(cleanText(head))) + "\n")
	b.WriteString(styleFaint.Render(statusLabel(info)+" · "+counter(info)) + "\n\n")
	for _, t := range m.grp.Transcript(id) {
		if t.Error != "" {
			b.WriteString(styleError.Render(cleanText(fmt.Sprintf("✗ %s: %s", t.From, t.Error))) + "\n\n")
			continue
		}
		b.WriteString(styleMoon.Render(cleanText(fmt.Sprintf("%s · %d", t.From, t.Turn))) + "\n" + m.markdown(t.Text) + "\n\n")
	}
	if v.speaking != "" {
		b.WriteString(styleMoon.Render(cleanText(v.speaking)) + "\n" + wrap.Render(cleanText(v.streaming.String())+"▍") + "\n\n")
	}
	switch {
	case info.Status == group.Open && info.AtLimit && info.BudgetMoon != "":
		b.WriteString(styleNote.Render("· "+noteWrap.Render(cleanText(i18n.Sprintf("%s used its token budget. Type /budget <n> on %s or /extend [turns] to continue, or /close to end the group.", info.BudgetMoon, info.BudgetMoon)))) + "\n\n")
	case info.Status == group.Open && info.AtLimit:
		b.WriteString(styleNote.Render("· "+noteWrap.Render(i18n.T("The group reached its limit. Type /extend [turns] to continue or /close to end it."))) + "\n\n")
	case info.Status == group.Open && info.Paused:
		b.WriteString(styleNote.Render("· "+noteWrap.Render(i18n.T("This group was open when moons stopped. Type /resume to continue or /close to end it."))) + "\n\n")
	case info.Status == group.Closed && info.CloseReason == group.ReasonResolved:
		b.WriteString(styleNote.Render("· "+noteWrap.Render(cleanText(i18n.Sprintf("Resolved: %s", info.Resolution)))) + "\n\n")
	case info.Status == group.Closed:
		b.WriteString(styleNote.Render("· "+i18n.T("Closed by you.")) + "\n\n")
	case info.Status == group.Failed:
		b.WriteString(styleError.Render("✗ "+i18n.T("Every member failed in a row; the group stopped.")) + "\n\n")
	}
	switch {
	case info.Summary != "":
		b.WriteString(styleMoon.Render(i18n.T("Decision summary")) + "\n" + m.markdown(info.Summary) + "\n\n")
	case info.SummaryPending && info.SummaryError != "":
		b.WriteString(styleError.Render("✗ "+noteWrap.Render(cleanText(i18n.Sprintf("The summary failed: %s. The transcript is saved; type /summarize to retry.", info.SummaryError)))) + "\n\n")
	case info.SummaryPending:
		b.WriteString(styleNote.Render("· "+i18n.T("Writing the decision summary…")) + "\n\n")
	}
	if info.Status == group.Closed || info.Status == group.Failed {
		b.WriteString(styleFaint.Render(i18n.T("Read-only history.")) + "\n")
	}
	for _, e := range v.notes {
		if e.role == roleError {
			b.WriteString(styleError.Render("✗ "+cleanText(e.text)) + "\n\n")
		} else {
			b.WriteString(styleNote.Render("· "+cleanText(e.text)) + "\n\n")
		}
	}
	return b.String()
}

func groupMark(info group.Info) string {
	switch {
	case info.Status == group.Open && (info.AtLimit || info.Paused):
		return "‖"
	case info.Status == group.Open:
		return "●"
	case info.Status == group.Failed:
		return "✗"
	default:
		return "✓"
	}
}

func (m *Model) groupSidebar() string {
	if len(m.groupIDs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n" + styleHeading.Render(i18n.T("Groups")) + "\n")
	base := len(m.moons) + len(m.channels)
	for i, id := range m.groupIDs {
		info, _ := m.grp.Get(id)
		line := groupMark(info) + " " + cleanText(info.Topic)
		if lipgloss.Width(line) > sidebarWidth-4 {
			line = string([]rune(line)[:sidebarWidth-5]) + "…"
		}
		if base+i == m.sel {
			line = styleSel.Render(line)
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func (m *Model) groupStatus(id string) string {
	info, _ := m.grp.Get(id)
	return styleStatus.Width(m.width).Render(fmt.Sprintf(" %s · %s · %s",
		i18n.T("group"), statusLabel(info), counter(info)))
}
