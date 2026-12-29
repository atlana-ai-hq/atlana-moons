package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// The decision panel (docs/adr/0011-decision-panel.md) shows one request that
// waits for the person: who asks, what for, and what an answer would do. It
// belongs to that request: another one never takes its place. Its answers are
// the chats' own (decision_answer.go).

// Its buttons, by what they do. The focus is remembered by button, so one
// that comes or goes doesn't move it to another.
const (
	buttonBack     = "back"
	buttonActivity = "activity"
	buttonReport   = "report"
	buttonGit      = "git"
	buttonYes      = "yes"
	buttonRest     = "rest"
	buttonNo       = "no"
	buttonSend     = "send"
	fieldReason    = "reason" // not a button: where the text is typed
	buttonChat     = "chat"
	buttonCheck    = "check"
	buttonPrev     = "prev"
	buttonNext     = "next"
)

type button struct {
	id, label string
	off       bool // shown, and can't get the focus
}

// panel is the view state of an open decision.
type panel struct {
	d     mission.Decision // as it was when it opened
	focus string           // a button; "" is Back
	top   int

	seen    string // the commit a task offered when the panel opened
	sending bool   // an answer is on its way
	sent    bool   // one was
	fail    string // why the last one didn't go through
	// The rejection being written; asking is set while its field shows.
	asking bool
	reason textinput.Model

	// A task's review. gen tells the answers to the last check from older ones.
	gen     int
	loading bool
	have    bool
	review  mission.TaskReview
	at      time.Time
	err     string

	file     int // 0 is the review, n its nth changed file
	wantNext bool
	patch    mission.ReviewPatch // the pages read so far, as one
	next     int                 // where its next page starts; 0 for none
	lines    []string            // of the patch, for a width of linesW
	linesW   int
}

// reviewMsg is a review, or a page of one, that arrived.
type reviewMsg struct {
	gen int
	q   mission.ReviewRequest
	v   mission.TaskReview
	err error
}

// openDecision opens the panel of a decision that waits.
func (m *Model) openDecision(key string) {
	for _, d := range m.missionState().Decisions {
		if keyDecision+d.ID == key {
			p := &panel{d: d, seen: m.seenCommit(d.ID), reason: newReason()}
			m.shell.layers = append(m.shell.layers, layer{kind: layerPanel, key: key, panel: p})
			if d.Kind == mission.DecideMerge {
				m.checkReview(p)
			}
			return
		}
	}
}

// checkReview reads the review again, from its start.
func (m *Model) checkReview(p *panel) {
	m.shell.gen++
	*p = panel{d: p.d, focus: p.focus, gen: m.shell.gen, seen: p.seen, sent: p.sent, fail: p.fail, reason: p.reason}
	m.askReview(p, mission.ReviewRequest{Task: p.d.ID})
}

func (m *Model) askReview(p *panel, q mission.ReviewRequest) {
	r, ok := m.tasks.(Reviewer)
	if !ok {
		p.err = i18n.T("this session can't review tasks")
		return
	}
	p.loading, p.err = true, ""
	ctx, gen := m.ctx, p.gen
	m.after = append(m.after, func() tea.Msg {
		v, err := r.ReviewTask(ctx, q)
		return reviewMsg{gen: gen, q: q, v: v, err: err}
	})
}

// onReview takes an answer, unless its panel closed or asked again since.
func (m *Model) onReview(msg reviewMsg) {
	var p *panel
	for _, l := range m.shell.layers {
		if l.panel != nil && l.panel.gen == msg.gen {
			p = l.panel
		}
	}
	if p == nil {
		return
	}
	current := ""
	if p.file > 0 {
		current = p.review.Files[p.file-1].Path
	}
	if msg.q.Path != "" && msg.q.Path != current {
		return // another file is open by now, and asked for its own
	}
	p.loading = false
	switch {
	case msg.err != nil:
		p.err, p.wantNext = msg.err.Error(), false
	case !msg.q.Page():
		p.have, p.review, p.at = true, msg.v, m.now()
	case msg.q.Path == "":
		p.review.Files, p.review.Next = append(p.review.Files, msg.v.Files...), msg.v.Next
		if p.wantNext {
			p.wantNext = false
			m.showFile(p, p.file+1)
		}
	case msg.v.Patch != nil:
		text := p.patch.Text
		p.patch = *msg.v.Patch
		p.patch.Text = text + p.patch.Text
		p.next, p.lines = msg.v.Next, nil
	}
}

// showFile opens the nth changed file, or the review for 0.
func (m *Model) showFile(p *panel, n int) {
	if n > len(p.review.Files) { // the list has another page
		if p.review.Next > 0 && !p.loading {
			p.wantNext = true
			m.askReview(p, mission.ReviewRequest{Task: p.d.ID, Commit: p.review.Commit, Offset: p.review.Next})
		}
		return
	}
	p.file, p.top, p.err, p.loading, p.wantNext = n, 0, "", false, false
	p.patch, p.next, p.lines = mission.ReviewPatch{}, 0, nil
	if n > 0 {
		m.askReview(p, mission.ReviewRequest{Task: p.d.ID, Commit: p.review.Commit, Path: p.review.Files[n-1].Path})
	}
}

// morePages reads on when the person scrolls past what there is.
func (m *Model) morePages(p *panel) {
	switch {
	case p.loading || !p.have || p.err != "":
	case p.file > 0 && p.next > 0:
		m.askReview(p, mission.ReviewRequest{Task: p.d.ID, Commit: p.review.Commit, Path: p.review.Files[p.file-1].Path, Offset: p.next})
	case p.file == 0 && p.review.Next > 0:
		m.askReview(p, mission.ReviewRequest{Task: p.d.ID, Commit: p.review.Commit, Offset: p.review.Next})
	}
}

// waits is the panel's decision as it is now; false once it was answered or
// withdrawn.
func (m *Model) waits(p *panel) (mission.Decision, bool) {
	i := -1
	list := m.missionState().Decisions
	if p != nil {
		i = slices.IndexFunc(list, func(d mission.Decision) bool { return d.ID == p.d.ID && d.Kind == p.d.Kind })
	}
	if i < 0 {
		return mission.Decision{}, false
	}
	return list[i], true
}

func (m *Model) panelButtons(p *panel) []button {
	out := []button{{id: buttonBack, label: i18n.T("Back")}}
	if _, ok := m.waits(p); !ok || p.sending {
		return out
	}
	if p.asking {
		return append(out, button{id: buttonSend, label: i18n.T("Send the rejection")})
	}
	out = append(out, m.answerButtons(p)...)
	out = append(out, button{id: buttonChat, label: i18n.T("Open the chat")})
	if p.d.Kind != mission.DecideMerge {
		return out
	}
	out = append(out, button{id: buttonCheck, label: i18n.T("Check again")})
	switch {
	case p.file > 1:
		out = append(out, button{id: buttonPrev, label: i18n.T("Previous file")})
	case p.file == 1:
		out = append(out, button{id: buttonPrev, label: i18n.T("The review")})
	}
	if p.file < len(p.review.Files) || p.review.Next > 0 {
		out = append(out, button{id: buttonNext, label: i18n.T("Next file")})
	}
	return out
}

// asks reports whether the field for the reason shows: its Send button does.
func asks(list []button) bool {
	return slices.ContainsFunc(list, func(b button) bool { return b.id == buttonSend })
}

// focusedButton is the place of the button with the focus, -1 for the text
// field. Back takes it when that button is gone or off.
func focusedButton(p *panel, list []button) int {
	if asks(list) && p.focus == fieldReason {
		return -1
	}
	return max(slices.IndexFunc(list, func(b button) bool { return b.id == p.focus && !b.off }), 0)
}

// moveFocus goes to the next button by step, and through the text field
// while it shows.
func moveFocus(p *panel, list []button, step int) {
	stops := []string{}
	if asks(list) {
		stops = append(stops, fieldReason)
	}
	for _, b := range list {
		if !b.off {
			stops = append(stops, b.id)
		}
	}
	i := max(slices.Index(stops, p.focus), 0)
	p.focus = stops[(i+step+len(stops))%len(stops)]
}

// panelKey handles a key in the panel. Only Enter on a button answers, and
// the first button is Back.
func (m *Model) panelKey(p *panel, k string) {
	list := m.panelButtons(p)
	i := focusedButton(p, list)
	if i >= 0 { // a button that went away doesn't get the focus back later
		p.focus = list[i].id
	}
	w, h := m.bodySize()
	lines, room := len(m.panelLines(p, w-2)), m.panelRoom(p, w, h)
	end := max(lines-room, 0)
	switch k {
	case "esc":
		if asks(list) {
			stopAsking(p)
			return
		}
		m.closeTop()
	case "tab", "right":
		moveFocus(p, list, 1)
	case "shift+tab", "left":
		moveFocus(p, list, -1)
	case "up":
		p.top = max(min(p.top, end)-1, 0)
	case "pgup":
		p.top = max(min(p.top, end)-10, 0)
	case "down", "pgdown":
		step := 1
		if k == "pgdown" {
			step = 10
		}
		if p.top+step > end {
			m.morePages(p)
		}
		p.top = min(p.top+step, end)
	case "enter":
		if i >= 0 {
			m.pressButton(p, list[i].id)
		}
	}
}

func (m *Model) pressButton(p *panel, id string) {
	switch id {
	case buttonBack:
		if asks(m.panelButtons(p)) {
			stopAsking(p)
			return
		}
		m.closeTop()
	case buttonYes, buttonRest, buttonNo, buttonSend:
		m.pressAnswer(p, id)
	case buttonChat:
		m.openChat(p.d.Chat)
	case buttonCheck:
		p.fail = "" // it was about the review before this one
		m.checkReview(p)
	case buttonPrev:
		m.showFile(p, p.file-1)
	case buttonNext:
		m.showFile(p, p.file+1)
	}
}

// buttonRows lays the buttons out in rows of w cells. The one with the focus
// is in brackets, so it doesn't depend on colour.
func buttonRows(list []button, focus, w int) []string {
	rows, used := []string{""}, 0
	for i, b := range list {
		text := "  " + b.label + "  "
		if i == focus {
			text = "[ " + b.label + " ]"
		}
		n := ansi.StringWidth(text)
		if used > 0 && used+n > w {
			rows, used = append(rows, ""), 0
		}
		used += n
		if i == focus {
			text = lipgloss.NewStyle().Bold(true).Foreground(colorNavy).Background(tokenIdentity).Render(text)
		}
		if b.off {
			text = toned(toneIdle, text)
		}
		rows[len(rows)-1] += text
	}
	return rows
}

// panelFoot is what stays under the text: the field for the reason, if it is
// open, and the buttons.
func (m *Model) panelFoot(p *panel, w int) []string {
	list := m.panelButtons(p)
	rows := buttonRows(list, focusedButton(p, list), w)
	if asks(list) {
		rows = append([]string{reasonLine(p, w)}, rows...)
	}
	return rows
}

// panelRoom is how many lines of text show above the buttons.
func (m *Model) panelRoom(p *panel, w, h int) int {
	return max(h-2-len(m.panelFoot(p, w-2))-1, 0)
}

// panelPane draws the panel over the whole body: its text scrolls, its
// buttons stay.
func (m *Model) panelPane(p *panel, w, h int, focused bool) []string {
	buttons := m.panelFoot(p, w-2)
	all := m.panelLines(p, w-2)
	room := m.panelRoom(p, w, h)
	lines, top := window(all, p.top, room)
	lines = slices.Clone(lines)
	for i := range lines {
		lines[i] = diffLine(lines[i])
	}
	for len(lines) < room {
		lines = append(lines, "")
	}
	rule := ""
	if top+room < len(all) || p.file > 0 && p.next > 0 || p.file == 0 && p.review.Next > 0 {
		rule = "─ " + i18n.T("↓ more") + " "
	}
	rule += strings.Repeat("─", max(w-2-ansi.StringWidth(rule), 0))
	if h-2 > len(buttons) { // else there is only room for the buttons
		lines = append(lines, lipgloss.NewStyle().Foreground(tokenBorder).Render(rule))
	}
	return pane(i18n.T("Decision"), append(lines, buttons...), w, h, focused)
}

// Text from a moon has a line on its left: nothing it says can pass for what
// moons says. A long line goes on after the second mark.
const (
	quoteMark = " │ "
	quoteMore = " ↳ "
)

// quoted is untrusted text, wrapped to w cells.
func quoted(text string, w int) []string {
	var out []string
	text = strings.ReplaceAll(strings.TrimRight(cleanText(text), "\n"), "\t", "    ")
	for line := range strings.SplitSeq(text, "\n") {
		mark := quoteMark
		for part := range strings.SplitSeq(ansi.Hardwrap(line, max(w-3, 1), true), "\n") {
			out = append(out, mark+part)
			mark = quoteMore
		}
	}
	return out
}

// diffLine colours a line of a patch by its first character.
func diffLine(line string) string {
	text, ok := strings.CutPrefix(line, quoteMark)
	switch {
	case !ok || text == "":
	case text[0] == '+':
		return quoteMark + toned(toneDone, text)
	case text[0] == '-':
		return quoteMark + toned(toneCritical, text)
	}
	return line
}

// panelText collects the lines of a panel of w cells.
type panelText struct {
	w   int
	out []string
}

func (t *panelText) say(text string) {
	for part := range strings.SplitSeq(ansi.Wrap(text, max(t.w-1, 1), ""), "\n") {
		t.out = append(t.out, " "+part)
	}
}

// add is say in a tone's colour.
func (t *panelText) add(tn tone, text string) {
	n := len(t.out)
	t.say(text)
	for i := n; i < len(t.out); i++ {
		t.out[i] = " " + toned(tn, t.out[i][1:])
	}
}

func (t *panelText) gap()             { t.out = append(t.out, "") }
func (t *panelText) head(text string) { t.gap(); t.add(toneIdle, text) }
func (t *panelText) field(name, value string) {
	if value != "" {
		t.say(name + ": " + value)
	}
}
func (t *panelText) quote(text string) { t.out = append(t.out, quoted(text, t.w)...) }

// panelLines is the panel's text.
func (m *Model) panelLines(p *panel, w int) []string {
	t := &panelText{w: w}
	d, ok := m.waits(p)
	if p.sending {
		t.add(toneDecision, toneDecision.mark()+" "+decisionText(p.d))
		t.gap()
		t.say(i18n.T("Sending your answer… You can close this; what happened shows at the bottom and in the chat."))
		return t.out
	}
	if p.fail != "" {
		t.add(toneCritical, toneCritical.mark()+" "+i18n.Sprintf("Your answer didn't go through: %s", nameText(p.fail)))
		t.gap()
	}
	if !ok && p.sent {
		t.add(toneDecision, toneDecision.mark()+" "+decisionText(p.d))
		t.gap()
		t.say(i18n.T("This doesn't wait any more."))
		return t.out
	}
	if !ok {
		t.add(toneDecision, toneDecision.mark()+" "+decisionText(p.d))
		t.gap()
		t.say(i18n.T("This doesn't wait any more: it was answered or withdrawn. Nothing was answered from here."))
		return t.out
	}
	if p.file > 0 {
		return append(t.out, m.fileLines(p, w)...)
	}
	t.add(toneDecision, toneDecision.mark()+" "+decisionText(d))
	if d.Kind == mission.DecideMerge {
		m.reviewText(t, p)
	} else {
		m.requestText(t, d)
	}
	t.head(i18n.T("To answer in the chat instead:"))
	switch d.Kind {
	case mission.DecideMerge:
		t.say("/approve " + d.ID)
		t.say("/reject " + d.ID + " " + i18n.T("<what to change>"))
	case mission.DecidePermission, mission.DecideScript:
		t.say(i18n.T("Tab, then y for yes or n for no"))
	case mission.DecideGate:
		step := nameText(d.Run) + " " + nameText(d.About)
		t.say("/workflow approve " + step)
		t.say("/workflow reject " + step + " " + i18n.T("<why>"))
	default:
		t.say(i18n.T("/approve, /edit or /reject, and /approve-rest for a step. They answer that chat's own request, else the oldest one waiting."))
	}
	return t.out
}

// effect says what each answer does.
func effect(t *panelText, yes, no string) {
	t.gap()
	t.field(i18n.T("If you approve"), yes)
	t.field(i18n.T("If you reject"), no)
}

// requestText is a request other than a merge: what it is and what an answer
// does.
func (m *Model) requestText(t *panelText, d mission.Decision) {
	toLead := i18n.T("your text goes to the orchestrator, which proposes again")
	switch d.Kind {
	case mission.DecidePermission:
		for _, q := range m.queue {
			if questionID(q.seq) == d.ID {
				effect(t, i18n.T("this one call runs; the next one asks again"), i18n.T("the call is denied and the moon goes on without it"))
				t.head(i18n.Sprintf("%s wants to use %s:", nameText(d.Actor), nameText(toolLabel(q.perm.Tool))))
				t.quote(q.perm.Summary)
			}
		}
	case mission.DecideScript:
		if p := m.us6.pending; p != nil {
			scriptText(t, *p)
		}
	case mission.DecideGate:
		effect(t, i18n.T("the run goes on to its next steps"), i18n.T("the step fails, with your text as the reason"))
		if d.Known == mission.Stale {
			t.add(toneUnknown, i18n.T("moons couldn't read the run just now: this may have been answered already."))
		}
		t.gap()
		t.field(i18n.T("Workflow"), nameText(d.Actor))
		t.field(i18n.T("Run"), nameText(d.Run))
		t.head(i18n.T("Question"))
		t.quote(cmp.Or(d.Question, i18n.T("unknown")))
	case mission.DecideGroup:
		for _, g := range m.props.queue {
			if g.p.ID != d.ID {
				continue
			}
			effect(t, i18n.T("the group opens and its moons start to talk, which uses tokens"), i18n.T("the group doesn't open; this takes no text"))
			t.gap()
			t.field(i18n.T("Channel"), nameText(g.ch))
			t.field(i18n.T("Members"), nameText("@"+strings.Join(g.p.Members, " @")))
			t.head(i18n.T("Topic"))
			t.quote(g.p.Topic)
			if g.p.Note != "" {
				t.quote(g.p.Note)
			}
		}
	default:
		for _, a := range m.plans {
			if a.ask.ID == d.ID {
				m.askText(t, a.ask, toLead)
			}
		}
	}
}

func scriptText(t *panelText, p ScriptApprovalMsg) {
	r := p.Request
	no := i18n.T("it doesn't run")
	switch {
	case r.MCP != nil:
		effect(t, i18n.T("the server starts, now and in later turns, until its command changes"), no)
		t.gap()
		t.field(i18n.T("MCP server"), nameText(r.MCP.Server))
		t.head(i18n.T("Command"))
		t.quote(mcpCommandLine(r.MCP))
	case r.Endpoint != "":
		effect(t, i18n.T("this moon's conversation and LOCAL_API_KEY go to this address, now and in later turns"), i18n.T("nothing is sent there"))
		t.head(i18n.T("Address"))
		t.quote(r.Endpoint)
	default:
		effect(t, i18n.T("the script runs, now and in later turns, until it changes. This covers the moon folder only, not files outside it"), no)
		t.gap()
		t.field(i18n.T("Script"), nameText(r.Script.Name))
		t.head(i18n.T("Command"))
		t.quote(r.Script.Run)
	}
	if r.Changed {
		t.add(toneDecision, i18n.T("It changed since you approved it."))
	}
}

// askText is a plan, a delegation or a proposed moon.
func (m *Model) askText(t *panelText, a GoalAsk, no string) {
	switch a.Kind {
	case AskPlan:
		effect(t, i18n.T("the goal is stored and its steps can start"), no)
	case AskDelegate:
		effect(t, i18n.T("this step starts as one task. Approving the rest too starts the goal's later steps without asking"), no)
	case AskMoon:
		yes := i18n.T("the new-moon wizard opens in the chat, filled in; nothing is written before you finish it")
		if m.newMoon == nil {
			yes = i18n.T("the server writes the moon's file as it is shown here")
		}
		effect(t, yes, no)
	}
	t.gap()
	t.field(i18n.T("Goal"), nameText(a.Goal))
	t.field(i18n.T("Part of goal"), nameText(a.Parent))
	if a.Changed {
		t.add(toneDecision, i18n.T("This step isn't the one in the plan you approved."))
	}
	for _, s := range a.Steps {
		t.head(fmt.Sprintf("%d. %s · @%s", s.N, nameText(s.Title), nameText(s.Template)))
		t.quote(s.Prompt)
	}
	if p := a.Proposal; p != nil {
		if a.Clash {
			t.add(toneDecision, i18n.T("A moon with this name exists already."))
		}
		t.field(i18n.T("Name"), nameText(p.Name))
		t.field(i18n.T("Role"), nameText(p.Role))
		t.field(i18n.T("Provider"), nameText(p.Provider))
		t.field(i18n.T("Access"), cmp.Or(nameText(p.Access), i18n.T("none")))
		t.head(i18n.T("Purpose"))
		t.quote(p.Purpose)
		if len(p.Tasks) > 0 {
			t.head(i18n.T("Tasks"))
			t.quote("- " + strings.Join(p.Tasks, "\n- "))
		}
	}
}

func shortCommit(sha string) string { return sha[:min(7, len(sha))] }

// problem is what went wrong or is out of date in a review.
func (m *Model) problem(t *panelText, p *panel) {
	if p.err != "" {
		t.add(toneCritical, i18n.Sprintf("The review couldn't be read: %s", nameText(p.err)))
	}
	if p.have && p.review.Commit != m.seenCommit(p.d.ID) {
		t.add(toneCritical, i18n.T("The task has reported again: this review is of an older report. Check again."))
	}
}

// reviewText is a task's merge: what it brings in, where, and what stops it.
func (m *Model) reviewText(t *panelText, p *panel) {
	t.gap()
	m.problem(t, p)
	if !p.have {
		if p.loading {
			t.add(toneIdle, i18n.T("Reading the task's changes…"))
		}
		return
	}
	v := p.review
	into := cmp.Or(nameText(v.Into.Branch), i18n.T("no branch"))
	if v.Into.Commit != "" {
		into += " (" + shortCommit(v.Into.Commit) + ")"
	}
	yes := i18n.Sprintf("commit %s is merged into %s, then the task's folder and branch are removed. Commits: %d", shortCommit(v.Commit), into, v.Commits)
	switch {
	case v.Merged != "":
		yes = i18n.Sprintf("nothing is merged again: it's in already, as %s. The task closes", shortCommit(v.Merged))
	case v.Host != "":
		yes = i18n.Sprintf("what the task pushed is fetched, checked and merged into %s", into)
	case v.Commits == 0:
		yes = i18n.T("nothing is merged, because the task brings nothing new. It closes, and its folder and branch are removed")
	}
	t.field(i18n.T("If you approve"), yes)
	t.field(i18n.T("If you reject"), i18n.T("your text goes to the task, which works on"))
	t.gap()
	if len(v.Blockers) == 0 {
		t.add(toneDone, toneDone.mark()+" "+i18n.T("Nothing known stands in the way"))
	}
	for _, b := range v.Blockers {
		t.add(toneCritical, toneCritical.mark()+" "+i18n.Sprintf("Blocked: %s", nameText(b.Text)))
	}
	switch v.Trial {
	case mission.TrialClean:
		t.add(toneDone, toneDone.mark()+" "+i18n.T("Conflicts: none in a trial merge"))
	case mission.TrialConflicts:
		t.add(toneDecision, toneDecision.mark()+" "+i18n.Sprintf("Conflicts in %s. Approving merges nothing and sends the conflict to the task", nameText(strings.Join(v.Conflicts, ", "))))
	case mission.TrialUnknown:
		t.add(toneUnknown, toneUnknown.mark()+" "+i18n.T("Conflicts: not checked"))
	}
	t.add(toneIdle, i18n.Sprintf("Checked at %s. Approving checks everything again, and looks for secrets.", p.at.Local().Format("15:04:05")))
	t.head(i18n.T("Its report"))
	t.quote(cmp.Or(v.Report, i18n.T("(empty)")))
	if v.TotalFiles > 0 {
		t.head(i18n.Sprintf("Changed files: %d (+%d -%d). Next file shows each one.", v.TotalFiles, v.Added, v.Deleted))
		for _, f := range v.Files {
			t.quote(fileText(f))
		}
		if n := v.TotalFiles - len(v.Files); n > 0 {
			t.say(i18n.Sprintf("%d more files", n))
		}
	}
	filtersText(t, v.FiltersOff)
}

func filtersText(t *panelText, off []string) {
	if len(off) > 0 {
		t.add(toneUnknown, i18n.Sprintf("Content filters the repository sets weren't run, so files that use them can look different here: %s", nameText(strings.Join(off, ", "))))
	}
}

func fileText(f mission.ReviewFile) string {
	text := f.Status + " " + nameText(f.Path)
	switch {
	case f.Kind == "symlink":
		text += " · " + i18n.T("symlink")
	case f.Kind == "submodule":
		text += " · " + i18n.T("submodule")
	}
	if f.Binary {
		return text + " · " + i18n.T("binary")
	}
	return fmt.Sprintf("%s · +%d -%d", text, f.Added, f.Deleted)
}

// fileLines is one changed file with its patch. The patch can be long, so its
// lines are kept until it or the width changes.
func (m *Model) fileLines(p *panel, w int) []string {
	t := &panelText{w: w}
	f := p.review.Files[p.file-1]
	t.say(i18n.Sprintf("File %d of %d", p.file, p.review.TotalFiles))
	t.say(fileText(f))
	m.problem(t, p)
	if p.patch.Redacted {
		t.add(toneCritical, i18n.T("Something that looks like a secret is hidden here."))
	}
	if p.patch.Path != "" && !p.patch.Complete {
		t.add(toneDecision, i18n.T("This patch is too large to show to its end. Look at the rest in the task's folder."))
	}
	filtersText(t, p.review.FiltersOff)
	t.gap()
	if p.lines == nil || p.linesW != w {
		p.lines, p.linesW = []string{}, w
		if p.patch.Text != "" {
			p.lines = quoted(p.patch.Text, w)
		}
	}
	out := append(t.out, p.lines...)
	switch {
	case p.loading:
		out = append(out, " "+toned(toneIdle, i18n.T("Reading the task's changes…")))
	case p.patch.Path != "" && p.patch.Text == "":
		out = append(out, " "+toned(toneIdle, i18n.T("There is no text to show.")))
	}
	return out
}
