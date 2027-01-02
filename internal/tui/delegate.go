package tui

// US-38: /delegate starts a task, a new instance of a moon with its own
// chat, branch and worktree. US-39: tasks sit under their moon in the
// sidebar with their status, report to the chat that delegated them, and
// can be cancelled, discarded and resumed.

import (
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// Delegator starts and follows delegated tasks.
// Distributor starts the plan's ready streams as tasks (US-47). The app's
// Delegator implements it; text says what was started, or would be with
// dry set.
type Distributor interface {
	Distribute(ctx context.Context, dry bool) (text string, err error)
}

type Delegator interface {
	// Delegate starts a task of the moon named name on prompt, typed in
	// chat. The task runs the prompt as its first turn. note, when not
	// empty, goes first in the task's chat (for example: the moon can't
	// change files).
	Delegate(ctx context.Context, name, prompt, chat string) (task Moon, note string, err error)
	// Tasks are the tasks there already are (restored after a restart, or
	// running on the server an attached TUI joins).
	Tasks() []Moon
	// Updates tell every change to a task. One reader takes them.
	Updates() <-chan TaskUpdate
	Cancel(ctx context.Context, id string) error
	Discard(ctx context.Context, id string) error
	Resume(ctx context.Context, id string) error
	// Approve merges a reported task into the checked-out branch (US-40),
	// unless it offers another commit than the one the person saw;
	// note goes to the approval log.
	Approve(ctx context.Context, id, commit, note string) (TaskMerge, error)
	// Reject sends a reported task back to work with text as its next turn,
	// unless it offers another commit than the one the person saw.
	Reject(ctx context.Context, id, commit, text string) error
	// Resolve starts a task of the moon named name ("" for id's own) that
	// resolves task id's merge conflict (US-50).
	Resolve(ctx context.Context, id, name string) (task Moon, note string, err error)
}

// Reviewer shows what approving a task would do, and approves what was
// shown (mission-control US-3).
type Reviewer interface {
	ReviewTask(ctx context.Context, q mission.ReviewRequest) (mission.TaskReview, error)
	// ApproveInto is Approve, refused too when the merge would go into
	// another branch or commit than into.
	ApproveInto(ctx context.Context, id, commit string, into mission.Target, note string) (TaskMerge, error)
}

// Reporter reads a task's last report, whole when moons still has it.
type Reporter interface {
	TaskReport(ctx context.Context, q mission.ReportRequest) (mission.ReportPage, error)
}

// GitReader reads the Git state of the project and its tasks, and never writes.
type GitReader interface {
	Git(ctx context.Context, q mission.GitRequest) (mission.GitPage, error)
}

// EvidenceReader reads the saved runs and the alerts, and never writes.
type EvidenceReader interface {
	Evidence(ctx context.Context, q mission.EvidenceRequest) (mission.EvidencePage, error)
}

// RemoteDelegator runs a task on a worker machine (US-33): /delegate --on.
type RemoteDelegator interface {
	DelegateOn(ctx context.Context, name, prompt, chat, host string) (task Moon, note string, err error)
}

// StepStarter starts a step of a goal across repositories (US-56) as the task
// id, which the caller chose and wrote down first. It refuses an id it knows.
type StepStarter interface {
	StartStep(ctx context.Context, id, moon, prompt, goal string) (task Moon, note string, err error)
}

// GoalStepper does a step of a goal across repositories with an orchestrator
// (US-57): as the goal id of its project, which the caller chose and wrote down
// first.
type GoalStepper interface {
	// StartGoal refuses an id it knows. budget 0 is none.
	StartGoal(id, moon, prompt, parent string, budget int) error
	StopGoal(id string) error
	ResumeStep(id string, budget int) error
}

// TaskMerge is what approving a task did.
type TaskMerge struct {
	Into   string `json:"into"`
	Commit string `json:"commit,omitempty"` // "" when the task changed nothing
	Note   string `json:"note,omitempty"`
}

// TaskUpdate is a change to a task.
type TaskUpdate struct {
	ID, Moon, Status, Chat string
	Task                   Moon              // the task, for one this view may not have yet
	Report                 *TaskReport       // set when a turn ended or failed
	Removed                bool              // discarded
	Pending                bool              // its merge waits for /approve or /reject (US-40)
	Note                   string            // what --auto-approve did, for the delegating chat (US-41)
	Facts                  mission.TaskFacts // as of this change
}

// FactsOf is a task's facts, empty when it can't tell them.
func FactsOf(t Moon) mission.TaskFacts {
	if f, ok := t.(interface{ TaskFacts() mission.TaskFacts }); ok {
		return f.TaskFacts()
	}
	return mission.TaskFacts{}
}

// TaskReport is what a task tells the chat that delegated it.
type TaskReport struct {
	Reply, Commit string
	Files         []string
	Err, Note     string
}

// WithDelegate turns on /delegate and the task view.
func WithDelegate(d Delegator) Option { return func(m *Model) { m.tasks = d } }

// taskRun is a Moon that is a task.
type taskRun interface {
	TaskOf() string     // the template's name
	TaskStatus() string // working, reported, approved, cancelled, failed, paused
}

// pendingTask is a task that can tell whether its merge waits.
type pendingTask interface{ TaskPending() bool }

func isTask(mo Moon) bool {
	_, ok := mo.(taskRun)
	return ok
}

// delegatedMsg ends a /delegate started in the background.
type delegatedMsg struct {
	task Moon
	note string
	from string // the chat /delegate was typed in
	err  error
}

// taskUpdateMsg carries a TaskUpdate into Update.
type taskUpdateMsg struct{ u TaskUpdate }

// taskDoneMsg ends a /cancel, /discard or /resume run in the background.
type taskDoneMsg struct {
	from, text string
	gate       string // the workflow gate it answered
	err        error
}

func init() {
	registerCommand("delegate", "/delegate <@moon> [--on <host>] --prompt <text>", func(m *Model, args []string) error {
		if m.tasks == nil {
			return i18n.New("tasks aren't available in this session")
		}
		host, args, ok := onArg(args)
		if !ok {
			return usageErr(commands["delegate"])
		}
		name, prompt, ok := delegateArgs(args)
		if !ok {
			return usageErr(commands["delegate"])
		}
		if mo := m.byName(name); mo == nil || isTask(mo) {
			return i18n.Errorf("unknown_moon: there is no moon named %s", name)
		}
		from, d, ctx := m.currentName(), m.tasks, m.ctx
		rd, remote := d.(RemoteDelegator)
		if host != "" && !remote {
			return i18n.New("remote workers aren't available in this session")
		}
		if host != "" {
			m.note(from, roleNote, i18n.Sprintf("starting a task of %s on %s…", name, host))
		} else {
			m.note(from, roleNote, i18n.Sprintf("starting a task of %s…", name))
		}
		// git makes the worktree: off the update loop.
		m.after = append(m.after, func() tea.Msg {
			if host != "" {
				t, note, err := rd.DelegateOn(ctx, name, prompt, from, host)
				return delegatedMsg{task: t, note: note, from: from, err: err}
			}
			t, note, err := d.Delegate(ctx, name, prompt, from)
			return delegatedMsg{task: t, note: note, from: from, err: err}
		})
		return nil
	})
	registerCommand("cancel", "/cancel [task]", func(m *Model, args []string) error {
		id, err := m.taskTarget(args)
		if err != nil {
			return err
		}
		from, d, ctx := m.currentName(), m.tasks, m.ctx
		m.note(from, roleNote, i18n.Sprintf("cancelling task %s…", id))
		m.after = append(m.after, func() tea.Msg {
			err := d.Cancel(ctx, id)
			return taskDoneMsg{from: from, err: err, text: i18n.Sprintf("task %s is cancelled; its branch %s keeps its work. /discard deletes it", id, "moons/task-"+id)}
		})
		return nil
	})
	registerCommand("discard", "/discard [task]", func(m *Model, args []string) error {
		id, err := m.taskTarget(args)
		if err != nil {
			return err
		}
		from, d, ctx := m.currentName(), m.tasks, m.ctx
		if from == id { // its chat goes away
			from = m.taskOf(id)
		}
		m.after = append(m.after, func() tea.Msg {
			err := d.Discard(ctx, id)
			return taskDoneMsg{from: from, err: err, text: i18n.Sprintf("task %s is discarded: its branch, worktree and chat are deleted", id)}
		})
		return nil
	})
}

// taskTarget is the task a command names ("t_…" or "@t_…"), or the task
// whose chat is open.
func (m *Model) taskTarget(args []string) (string, error) {
	if m.tasks == nil {
		return "", i18n.New("tasks aren't available in this session")
	}
	if len(args) > 1 {
		return "", i18n.New("name one task, or run the command in the task's chat")
	}
	name := m.currentName()
	if len(args) == 1 {
		name = strings.TrimPrefix(args[0], "@")
	}
	if mo := m.byName(name); mo != nil && isTask(mo) {
		return name, nil
	}
	if len(args) == 0 {
		return "", i18n.New("open a task's chat, or name the task: /cancel t_…")
	}
	return "", i18n.Errorf("there is no task %s", name)
}

// taskOf is the template of task id; "" if it isn't one.
func (m *Model) taskOf(id string) string {
	if t, ok := m.byName(id).(taskRun); ok {
		return t.TaskOf()
	}
	return ""
}

// resumeTask is /resume for a task: the one named, or the open one.
func (m *Model) resumeTask(args []string) (bool, error) {
	if m.tasks == nil {
		return false, nil
	}
	name := m.currentName()
	if len(args) == 1 {
		name = strings.TrimPrefix(args[0], "@")
	}
	if mo := m.byName(name); mo == nil || !isTask(mo) {
		return false, nil
	}
	from, d, ctx := m.currentName(), m.tasks, m.ctx
	m.after = append(m.after, func() tea.Msg {
		err := d.Resume(ctx, name)
		return taskDoneMsg{from: from, err: err, text: i18n.Sprintf("%s can go on; send it a message", name)}
	})
	return true, nil
}

// delegateArgs reads `@moon --prompt "…"`, or `@moon` and the prompt as
// the rest of the line.
// onArg takes --on <host> out of args (US-33).
func onArg(args []string) (host string, rest []string, ok bool) {
	for i := 0; i < len(args); i++ {
		if args[i] == "--on" {
			if i+1 >= len(args) || host != "" || strings.TrimSpace(args[i+1]) == "" {
				return "", nil, false
			}
			host = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	return host, rest, true
}

func delegateArgs(args []string) (name, prompt string, ok bool) {
	if len(args) == 0 {
		return "", "", false
	}
	name = strings.TrimPrefix(args[0], "@")
	var rest []string
	for i := 1; i < len(args); i++ {
		if args[i] == "--prompt" && i+1 < len(args) && prompt == "" {
			prompt = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	if prompt != "" && len(rest) > 0 {
		return "", "", false
	}
	if prompt == "" {
		prompt = strings.Join(rest, " ")
	}
	prompt = strings.TrimSpace(prompt)
	return name, prompt, name != "" && prompt != ""
}

// loadTasks puts the tasks there already are under their moons.
func (m *Model) loadTasks() {
	if m.tasks == nil {
		return
	}
	for _, t := range m.tasks.Tasks() {
		m.addTask(t)
		if p, ok := t.(pendingTask); ok && p.TaskPending() {
			m.waitMerge(t.Name(), FactsOf(t).Commit)
		}
	}
}

// listenTasks waits for the next task update.
func (m *Model) listenTasks() tea.Cmd {
	if m.tasks == nil {
		return nil
	}
	ch := m.tasks.Updates()
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return nil
		}
		return taskUpdateMsg{u}
	}
}

// addTask puts t in the sidebar right after its moon and the moon's other
// tasks; it reports false when t is there already.
func (m *Model) addTask(t Moon) bool {
	name := t.Name()
	if m.byName(name) != nil {
		return false
	}
	selected := m.currentName()
	at := len(m.moons)
	if of, ok := t.(taskRun); ok {
		for i, mo := range m.moons {
			if mo.Name() == of.TaskOf() {
				at = i + 1
				for at < len(m.moons) && isTask(m.moons[at]) && m.taskOf(m.moons[at].Name()) == of.TaskOf() {
					at++
				}
				break
			}
		}
	}
	m.moons = slices.Insert(m.moons, at, t)
	m.chats[name] = &chat{}
	m.knowLast(t)
	m.keepSelection(selected)
	return true
}

// removeTask takes task id out of the sidebar.
func (m *Model) removeTask(id string) {
	i := slices.IndexFunc(m.moons, func(mo Moon) bool { return mo.Name() == id })
	if i < 0 {
		return
	}
	selected := m.currentName()
	if selected == id {
		selected = m.taskOf(id)
	}
	m.moons = slices.Delete(m.moons, i, i+1)
	delete(m.chats, id)
	delete(m.last, id)
	m.keepSelection(selected)
}

// keepSelection selects name again after the list changed.
func (m *Model) keepSelection(name string) {
	for i := 0; i < len(m.moons)+len(m.channels)+len(m.groupIDs); i++ {
		m.sel = i
		if m.currentName() == name {
			return
		}
	}
	m.sel = 0
}

// onDelegated opens the new task's chat, or says why it didn't start.
func (m *Model) onDelegated(msg delegatedMsg) tea.Cmd {
	if msg.err != nil {
		m.note(msg.from, roleError, msg.err.Error())
		return nil
	}
	name := msg.task.Name()
	added := m.addTask(msg.task)
	if msg.note != "" {
		m.note(name, roleNote, msg.note)
	}
	m.note(msg.from, roleNote, i18n.Sprintf("task %s started; its chat is open", name))
	m.SelectMoon(name)
	if !added { // an update brought it first, and listens already
		return nil
	}
	return listen(msg.task)
}

// onTaskUpdate follows a task: a new one joins the sidebar, a report goes
// to the chat that delegated the task, a discarded one leaves.
func (m *Model) onTaskUpdate(u TaskUpdate) tea.Cmd {
	cmds := []tea.Cmd{m.listenTasks()}
	if f, ok := m.activity.(activityFollower); ok && u.Removed {
		f.Drop(u.ID)
	}
	switch {
	case u.Removed:
		m.removeTask(u.ID)
	case u.Task != nil && m.addTask(u.Task):
		cmds = append(cmds, listen(u.Task))
	}
	if u.Pending && !u.Removed {
		m.waitMerge(u.ID, u.Facts.Commit)
	} else {
		m.dropMerge(u.ID)
	}
	if u.Report != nil {
		to := u.Chat
		if m.chats[to] == nil {
			to = u.Moon
		}
		r := roleNote
		if u.Report.Err != "" {
			r = roleError
		}
		text := reportText(u)
		if u.Pending {
			text += "\n" + i18n.Sprintf("/approve %s merges it into your branch; /reject %s <text> sends it back with what to change.", u.ID, u.ID)
		}
		m.note(to, r, text)
	}
	if u.Note != "" {
		to := u.Chat
		if m.chats[to] == nil {
			to = u.Moon
		}
		m.note(to, roleNote, u.Note)
	}
	m.refresh()
	return tea.Batch(cmds...)
}

// reportText is a task's report as the delegating chat shows it.
func reportText(u TaskUpdate) string {
	r := u.Report
	if r.Err != "" {
		return i18n.Sprintf("task %s (%s) failed: %s", u.ID, u.Moon, r.Err)
	}
	var b strings.Builder
	b.WriteString(i18n.Sprintf("task %s (%s) reported:", u.ID, u.Moon))
	if reply := strings.TrimSpace(r.Reply); reply != "" {
		b.WriteString("\n" + reply)
	}
	switch {
	case r.Commit != "":
		short := r.Commit
		if len(short) > 7 {
			short = short[:7]
		}
		b.WriteString("\n" + i18n.Sprintf("commit %s on %s · %d files: %s", short, "moons/task-"+u.ID, len(r.Files), strings.Join(r.Files, ", ")))
	case r.Note != "":
		b.WriteString("\n" + r.Note)
	default:
		b.WriteString("\n" + i18n.T("no files changed"))
	}
	return b.String()
}

func (m *Model) onTaskDone(msg taskDoneMsg) tea.Cmd {
	if msg.err != nil {
		m.note(msg.from, roleError, msg.err.Error())
	} else {
		m.gateAnswered(msg.gate)
		m.note(msg.from, roleNote, msg.text)
	}
	m.refresh()
	return nil
}

// taskStatus is a task's status in the reader's language.
func taskStatus(t taskRun) string {
	switch s := t.TaskStatus(); s {
	case "working", "reported", "approved", "cancelled", "failed", "paused":
		if h, ok := t.(interface{ TaskHost() string }); ok && h.TaskHost() != "" {
			return i18n.Sprintf("%s on %s", i18n.T(s), h.TaskHost())
		}
		return i18n.T(s)
	default:
		return fmt.Sprint(s)
	}
}

// US-40: a reported task's merge waits for /approve or /reject, in one
// queue with the group proposals: the oldest goes first, unless the open
// chat is a waiting task.

// waitMerge queues task id's merge, once; commit is what the update shown
// now says approving it would merge.
func (m *Model) waitMerge(id, commit string) {
	if i := slices.IndexFunc(m.merges, func(w waiting) bool { return w.id == id }); i >= 0 {
		m.merges[i].commit = commit
		return
	}
	m.askSeq++
	m.merges = append(m.merges, waiting{id: id, seq: m.askSeq, commit: commit})
}

// seenCommit is the commit this terminal last showed for task id's merge.
func (m *Model) seenCommit(id string) string {
	for _, w := range m.merges {
		if w.id == id {
			return w.commit
		}
	}
	return ""
}

func (m *Model) dropMerge(id string) {
	m.merges = slices.DeleteFunc(m.merges, func(w waiting) bool { return w.id == id })
}

// waiting is a task whose merge waits; seq orders it among the proposals.
type waiting struct {
	id     string
	seq    int
	commit string // what this terminal showed
}

// mergeTarget is the task an answer goes to: the open chat's, when it
// waits, else the oldest waiting approval when that is a task.
func (m *Model) mergeTarget() (string, bool) {
	if len(m.merges) == 0 {
		return "", false
	}
	cur := m.currentName()
	for _, w := range m.merges {
		if w.id == cur {
			return w.id, true
		}
	}
	if len(m.props.queue) > 0 && m.props.queue[0].seq < m.merges[0].seq {
		return "", false
	}
	return m.merges[0].id, true
}

// namedMerge is the task an answer names first ("t_…" or "@t_…") and the
// rest of args; "" when it names none. A task that isn't waiting is refused:
// the answer must not go to another one.
func (m *Model) namedMerge(args []string) (string, []string, error) {
	if len(args) == 0 {
		return "", args, nil
	}
	id := strings.TrimPrefix(args[0], "@")
	if !strings.HasPrefix(id, "t_") {
		return "", args, nil
	}
	if slices.ContainsFunc(m.merges, func(w waiting) bool { return w.id == id }) {
		return id, args[1:], nil
	}
	if mo := m.byName(id); mo != nil && isTask(mo) {
		return "", nil, i18n.Errorf("task %s isn't waiting for an answer", id)
	}
	return "", nil, i18n.Errorf("there is no task %s", id)
}

func (m *Model) approveTask(id, note string) {
	from, d, ctx := m.currentName(), m.tasks, m.ctx
	commit := m.seenCommit(id)
	m.note(from, roleNote, i18n.Sprintf("merging task %s…", id))
	m.after = append(m.after, func() tea.Msg {
		res, err := d.Approve(ctx, id, commit, note)
		return taskDoneMsg{from: from, err: err, text: mergedText(id, res)}
	})
}

// mergedText says what approving task id did.
func mergedText(id string, res TaskMerge) string {
	text := i18n.Sprintf("task %s is approved; it changed nothing, so nothing was merged", id)
	if res.Commit != "" {
		text = i18n.Sprintf("task %s is merged into %s (%s); its worktree and branch are removed", id, res.Into, shortCommit(res.Commit))
	}
	if res.Note != "" {
		text += "\n" + res.Note
	}
	return text
}

func (m *Model) rejectTask(id, text string) error {
	if strings.TrimSpace(text) == "" {
		return i18n.New("say what to change: /reject <text>")
	}
	from, d, ctx := m.currentName(), m.tasks, m.ctx
	commit := m.seenCommit(id)
	m.after = append(m.after, func() tea.Msg {
		err := d.Reject(ctx, id, commit, text)
		return taskDoneMsg{from: from, err: err, text: i18n.Sprintf("task %s is back at work with what you said", id)}
	})
	return nil
}
