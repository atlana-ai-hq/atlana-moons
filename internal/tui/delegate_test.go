package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
)

// fakeTask is a running task: a moon that names its template.
type fakeTask struct {
	*fakeMoon
	of      string
	status  *string
	pending bool
}

func newTask(id, of, status string) fakeTask {
	return fakeTask{fakeMoon: newFake(id), of: of, status: &status}
}

func (f fakeTask) TaskOf() string     { return f.of }
func (f fakeTask) TaskStatus() string { return *f.status }
func (f fakeTask) TaskPending() bool  { return f.pending }

type fakeDelegator struct {
	calls   [][2]string
	chats   []string
	note    string
	err     error
	tasks   []Moon
	updates chan TaskUpdate
	commit  string   // the commit the last approval named
	done    []string // "cancel t_…", "discard t_…", "resume t_…"
}

func (d *fakeDelegator) Delegate(_ context.Context, name, prompt, chat string) (Moon, string, error) {
	d.calls = append(d.calls, [2]string{name, prompt})
	d.chats = append(d.chats, chat)
	if d.err != nil {
		return nil, "", d.err
	}
	return newTask("t_3f2a9c01ab2c", name, "working"), d.note, nil
}

func (d *fakeDelegator) Resolve(_ context.Context, id, name string) (Moon, string, error) {
	d.done = append(d.done, "resolve "+id+" "+name)
	if d.err != nil {
		return nil, "", d.err
	}
	return newTask("t_5e5e5e5e5e5e", "moon-fix", "working"), "", nil
}

func (d *fakeDelegator) Tasks() []Moon { return d.tasks }
func (d *fakeDelegator) Updates() <-chan TaskUpdate {
	if d.updates == nil {
		d.updates = make(chan TaskUpdate, 16)
	}
	return d.updates
}
func (d *fakeDelegator) Cancel(_ context.Context, id string) error {
	d.done = append(d.done, "cancel "+id)
	return d.err
}
func (d *fakeDelegator) Discard(_ context.Context, id string) error {
	d.done = append(d.done, "discard "+id)
	return d.err
}
func (d *fakeDelegator) Resume(_ context.Context, id string) error {
	d.done = append(d.done, "resume "+id)
	return d.err
}
func (d *fakeDelegator) Approve(_ context.Context, id, commit, note string) (TaskMerge, error) {
	d.done = append(d.done, "approve "+id+" "+note)
	d.commit = commit
	if d.err != nil {
		return TaskMerge{}, d.err
	}
	return TaskMerge{Into: "main", Commit: "abcdef1234567"}, nil
}
func (d *fakeDelegator) Reject(_ context.Context, id, commit, text string) error {
	d.commit = commit
	d.done = append(d.done, "reject "+id+" "+text)
	return d.err
}

// delegated runs what /delegate started and feeds the result back.
func delegated(t *testing.T, m *Model, cmd tea.Cmd) tea.Cmd {
	t.Helper()
	if cmd == nil {
		t.Fatal("/delegate started nothing")
	}
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		for _, c := range b {
			if c == nil {
				continue
			}
			if d, ok := c().(delegatedMsg); ok {
				msg = d
			}
		}
	}
	d, ok := msg.(delegatedMsg)
	if !ok {
		t.Fatalf("got %T", msg)
	}
	_, next := m.Update(d)
	return next
}

func delegateModel(d Delegator) (*Model, *fakeMoon) {
	a, b := newFake("moon-a-ui"), newFake("moon-b-dev")
	m := New([]Moon{a, b}, PlainText(), WithDelegate(d))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	return m, b
}

func TestDelegateOpensTaskChat(t *testing.T) {
	d := &fakeDelegator{}
	m, _ := delegateModel(d)
	typeText(m, `/delegate @moon-b-dev --prompt "add a settings page"`)
	_, cmd := m.Update(press("enter"))
	if strings.Contains(m.ta.Value(), "delegate") {
		t.Errorf("prompt not cleared: %q", m.ta.Value())
	}
	if next := delegated(t, m, cmd); next == nil {
		t.Error("the task's events aren't listened to")
	}
	if len(d.calls) != 1 || d.calls[0] != [2]string{"moon-b-dev", "add a settings page"} || d.chats[0] != "moon-a-ui" {
		t.Fatalf("calls %v from %v", d.calls, d.chats)
	}
	if cur := m.current(); cur == nil || cur.Name() != "t_3f2a9c01ab2c" {
		t.Fatalf("the task's chat isn't open: %v", cur)
	}
	// The task runs the prompt as its first turn.
	m.Update(ev("t_3f2a9c01ab2c", moon.EventTurnStart, "add a settings page"))
	m.Update(ev("t_3f2a9c01ab2c", moon.EventDelta, "Reading the settings code…"))
	golden.RequireEqual(t, frame(m))
	// The chat it was typed in says the task started.
	if c := m.chats["moon-a-ui"]; !strings.Contains(entriesText(c), "task t_3f2a9c01ab2c started") {
		t.Errorf("no note in the first chat: %q", entriesText(c))
	}
}

func entriesText(c *chat) string {
	var b strings.Builder
	for _, e := range c.entries {
		b.WriteString(e.text + "\n")
	}
	return b.String()
}

func TestDelegateUnknownMoon(t *testing.T) {
	d := &fakeDelegator{}
	m, _ := delegateModel(d)
	typeText(m, `/delegate @nope --prompt "do it"`)
	_, cmd := m.Update(press("enter"))
	if cmd != nil || len(d.calls) != 0 {
		t.Fatal("an unknown moon was delegated to")
	}
	if got := entriesText(m.chats["moon-a-ui"]); !strings.Contains(got, "unknown_moon: there is no moon named nope") {
		t.Errorf("chat %q", got)
	}
}

func TestDelegateAsksForThePrompt(t *testing.T) {
	d := &fakeDelegator{}
	m, _ := delegateModel(d)
	typeText(m, "/delegate @moon-b-dev")
	m.Update(press("enter"))
	if m.pal.asking == nil || m.pal.asking.specs[m.pal.asking.at].Name != "prompt" {
		t.Fatal("not asking for the prompt")
	}
	typeText(m, "fix the login bug")
	_, cmd := m.Update(press("enter"))
	delegated(t, m, cmd)
	if len(d.calls) != 1 || d.calls[0] != [2]string{"moon-b-dev", "fix the login bug"} {
		t.Fatalf("calls %v", d.calls)
	}
	// Tasks aren't offered where a command asks for a moon.
	typeText(m, "/delegate")
	m.Update(press("enter"))
	if p := m.pal.asking; p == nil || strings.Join(p.options, " ") != "@moon-a-ui @moon-b-dev" {
		t.Errorf("options %v", p)
	}
}

func TestDelegateNoteAndError(t *testing.T) {
	d := &fakeDelegator{note: "moon-b-dev has `access: read`, so this task only reads files and reports what it found"}
	m, _ := delegateModel(d)
	typeText(m, `/delegate @moon-b-dev --prompt "review it"`)
	_, cmd := m.Update(press("enter"))
	delegated(t, m, cmd)
	if got := entriesText(m.chats["t_3f2a9c01ab2c"]); !strings.Contains(got, "only reads files") {
		t.Errorf("task chat %q", got)
	}
	if !strings.Contains(m.sidebar(20), "task · working") {
		t.Error("the sidebar doesn't show the task's status")
	}

	d2 := &fakeDelegator{err: errors.New("not_a_git_repo: tasks need a git repository")}
	m2, _ := delegateModel(d2)
	typeText(m2, `/delegate @moon-b-dev --prompt "x"`)
	_, cmd = m2.Update(press("enter"))
	delegated(t, m2, cmd)
	if len(m2.moons) != 2 || !strings.Contains(entriesText(m2.chats["moon-a-ui"]), "not_a_git_repo") {
		t.Errorf("moons %d, chat %q", len(m2.moons), entriesText(m2.chats["moon-a-ui"]))
	}
}

func TestDelegateOffWhenAttached(t *testing.T) {
	m := model(newFake("moon-a-ui"))
	typeText(m, `/delegate @moon-a-ui --prompt "x"`)
	m.Update(press("enter"))
	if got := entriesText(m.chats["moon-a-ui"]); !strings.Contains(got, "tasks aren't available in this session") {
		t.Errorf("chat %q", got)
	}
}

func TestDelegateArgs(t *testing.T) {
	for _, c := range []struct {
		args         []string
		name, prompt string
		ok           bool
	}{
		{[]string{"@a", "--prompt", "do it"}, "a", "do it", true},
		{[]string{"a", "--prompt", "do it"}, "a", "do it", true},
		{[]string{"@a", "do", "it"}, "a", "do it", true},
		{[]string{"@a"}, "a", "", false},
		{[]string{"@a", "--prompt", "x", "extra"}, "", "", false},
		{nil, "", "", false},
	} {
		n, p, ok := delegateArgs(c.args)
		if n != c.name || p != c.prompt || ok != c.ok {
			t.Errorf("%v: %q %q %v", c.args, n, p, ok)
		}
	}
}

// runAfter runs what a command started in the background and feeds the
// results back, skipping the listeners.
func runAfter(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	var msgs []tea.Msg
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		for _, c := range b {
			if c != nil {
				msgs = append(msgs, c())
			}
		}
	} else {
		msgs = append(msgs, msg)
	}
	for _, msg := range msgs {
		switch msg.(type) {
		case taskDoneMsg, delegatedMsg, planDoneMsg, goalMsg:
			m.Update(msg)
		}
	}
}

// US-39: tasks sit under their moon with their status; a report reaches
// the chat that delegated the task.
func TestTasksUnderTheirMoonAndReports(t *testing.T) {
	d := &fakeDelegator{tasks: []Moon{newTask("t_aaaaaaaaaaaa", "moon-a-ui", "paused")}}
	m, _ := delegateModel(d)
	// The restored task is under moon-a-ui, before moon-b-dev.
	names := []string{}
	for _, mo := range m.moons {
		names = append(names, mo.Name())
	}
	if strings.Join(names, " ") != "moon-a-ui t_aaaaaaaaaaaa moon-b-dev" {
		t.Fatalf("order %v", names)
	}
	// A task started elsewhere (an attached TUI, the orchestrator) joins.
	b := newTask("t_bbbbbbbbbbbb", "moon-b-dev", "working")
	m.Update(taskUpdateMsg{TaskUpdate{ID: b.Name(), Moon: "moon-b-dev", Status: "working", Chat: "moon-a-ui", Task: b}})
	*b.status = "reported"
	m.Update(taskUpdateMsg{TaskUpdate{ID: b.Name(), Moon: "moon-b-dev", Status: "reported", Chat: "moon-a-ui",
		Report: &TaskReport{Reply: "Added the toggle.", Commit: "abcdef1234567", Files: []string{"settings.go", "settings_test.go"}}}})
	golden.RequireEqual(t, frame(m))
	got := entriesText(m.chats["moon-a-ui"])
	for _, want := range []string{"task t_bbbbbbbbbbbb (moon-b-dev) reported:", "Added the toggle.", "commit abcdef1 on moons/task-t_bbbbbbbbbbbb · 2 files: settings.go, settings_test.go"} {
		if !strings.Contains(got, want) {
			t.Errorf("parent chat lacks %q:\n%s", want, got)
		}
	}
	// A failed turn reports too; without a parent chat it goes to the moon's.
	m.Update(taskUpdateMsg{TaskUpdate{ID: b.Name(), Moon: "moon-b-dev", Status: "failed", Report: &TaskReport{Err: "provider_error: gone"}}})
	if got := entriesText(m.chats["moon-b-dev"]); !strings.Contains(got, "task t_bbbbbbbbbbbb (moon-b-dev) failed: provider_error: gone") {
		t.Errorf("moon chat %q", got)
	}
	// Discarded: it leaves the sidebar.
	m.SelectMoon(b.Name())
	m.Update(taskUpdateMsg{TaskUpdate{ID: b.Name(), Moon: "moon-b-dev", Removed: true}})
	if m.byName(b.Name()) != nil || m.chats[b.Name()] != nil || m.currentName() != "moon-b-dev" {
		t.Errorf("still there, or selection lost: %s", m.currentName())
	}
}

func TestCancelDiscardResume(t *testing.T) {
	d := &fakeDelegator{tasks: []Moon{newTask("t_aaaaaaaaaaaa", "moon-a-ui", "working")}}
	m, _ := delegateModel(d)
	// In a moon's chat, /cancel needs a task.
	m.ta.Reset()
	typeText(m, "/cancel")
	m.Update(press("enter"))
	if got := entriesText(m.chats["moon-a-ui"]); !strings.Contains(got, "open a task's chat, or name the task") {
		t.Errorf("chat %q", got)
	}
	m.ta.Reset()
	typeText(m, "/cancel t_nope")
	m.Update(press("enter"))
	if got := entriesText(m.chats["moon-a-ui"]); !strings.Contains(got, "there is no task t_nope") {
		t.Errorf("chat %q", got)
	}
	// Named from another chat.
	m.ta.Reset()
	typeText(m, "/cancel t_aaaaaaaaaaaa")
	_, cmd := m.Update(press("enter"))
	runAfter(m, cmd)
	if got := entriesText(m.chats["moon-a-ui"]); !strings.Contains(got, "task t_aaaaaaaaaaaa is cancelled") {
		t.Errorf("chat %q", got)
	}
	// In the task's chat, no name is needed.
	m.SelectMoon("t_aaaaaaaaaaaa")
	m.ta.Reset()
	typeText(m, "/resume")
	_, cmd = m.Update(press("enter"))
	runAfter(m, cmd)
	m.ta.Reset()
	typeText(m, "/discard")
	_, cmd = m.Update(press("enter"))
	runAfter(m, cmd)
	if strings.Join(d.done, ",") != "cancel t_aaaaaaaaaaaa,resume t_aaaaaaaaaaaa,discard t_aaaaaaaaaaaa" {
		t.Errorf("done %v", d.done)
	}
	// /discard's answer goes to the moon's chat: the task's is going away.
	if got := entriesText(m.chats["moon-a-ui"]); !strings.Contains(got, "task t_aaaaaaaaaaaa is discarded") {
		t.Errorf("chat %q", got)
	}
	// A refusal is shown.
	d.err = errors.New("invalid_transition: task t_aaaaaaaaaaaa is working; cancel it first with /cancel")
	m.ta.Reset()
	typeText(m, "/discard")
	_, cmd = m.Update(press("enter"))
	runAfter(m, cmd)
	if got := entriesText(m.chats["moon-a-ui"]); !strings.Contains(got, "cancel it first") {
		t.Errorf("chat %q", got)
	}
}

// US-40: /approve and /reject answer a task's merge: the open chat's, or
// the oldest waiting approval, group proposals included.
func TestApproveAndRejectTasks(t *testing.T) {
	a := newTask("t_aaaaaaaaaaaa", "moon-b-dev", "reported")
	a.pending = true
	d := &fakeDelegator{tasks: []Moon{a, newTask("t_bbbbbbbbbbbb", "moon-b-dev", "working")}}
	m, _ := delegateModel(d)
	run := func(line string) {
		t.Helper()
		m.ta.Reset()
		typeText(m, line)
		_, cmd := m.Update(press("enter"))
		runAfter(m, cmd)
	}
	// Restored as waiting: /approve from another chat takes the oldest.
	run("/approve ship it")
	if got := strings.Join(d.done, ","); got != "approve t_aaaaaaaaaaaa ship it" {
		t.Fatalf("done %q", got)
	}
	if got := entriesText(m.chats["moon-a-ui"]); !strings.Contains(got, "task t_aaaaaaaaaaaa is merged into main (abcdef1)") {
		t.Errorf("chat %q", got)
	}
	m.Update(taskUpdateMsg{TaskUpdate{ID: "t_aaaaaaaaaaaa", Moon: "moon-b-dev", Status: "approved"}})
	// b reports: the report says how to answer.
	m.Update(taskUpdateMsg{TaskUpdate{ID: "t_bbbbbbbbbbbb", Moon: "moon-b-dev", Status: "reported", Chat: "moon-a-ui", Pending: true,
		Report: &TaskReport{Reply: "done"}, Facts: mission.TaskFacts{Commit: "c0ffee"}}})
	if got := entriesText(m.chats["moon-a-ui"]); !strings.Contains(got, "/approve t_bbbbbbbbbbbb merges it into your branch") {
		t.Errorf("chat %q", got)
	}
	// /reject needs what to change; /edit is for proposals.
	d.done = nil
	run("/reject")
	run("/edit")
	got := entriesText(m.chats["moon-a-ui"])
	if len(d.done) != 0 || !strings.Contains(got, "say what to change") || !strings.Contains(got, "/edit changes a group proposal") {
		t.Errorf("done %v chat %q", d.done, got)
	}
	run("/reject smaller steps")
	if strings.Join(d.done, ",") != "reject t_bbbbbbbbbbbb smaller steps" || d.commit != "c0ffee" {
		t.Errorf("done %v", d.done)
	}
	m.Update(taskUpdateMsg{TaskUpdate{ID: "t_bbbbbbbbbbbb", Moon: "moon-b-dev", Status: "working"}})
	// Nothing waits.
	d.done = nil
	run("/approve")
	if len(d.done) != 0 || !strings.Contains(entriesText(m.chats["moon-a-ui"]), "nothing to approve") {
		t.Errorf("done %v", d.done)
	}
	// A refusal is shown and the task still waits.
	m.Update(taskUpdateMsg{TaskUpdate{ID: "t_bbbbbbbbbbbb", Moon: "moon-b-dev", Status: "reported", Pending: true}})
	d.err = errors.New("dirty_checkout: main has uncommitted changes; commit or stash them, then /approve again")
	run("/approve")
	if !strings.Contains(entriesText(m.chats["moon-a-ui"]), "commit or stash them") {
		t.Error("refusal not shown")
	}
	if id, ok := m.mergeTarget(); !ok || id != "t_bbbbbbbbbbbb" {
		t.Error("no longer waits")
	}
}

// The open task's chat goes first; otherwise the oldest waiting approval,
// a task's merge or a group proposal.
func TestMergeTargetOrder(t *testing.T) {
	d := &fakeDelegator{}
	m, _ := delegateModel(d)
	m.waitMerge("t_1", "")
	m.askSeq++
	m.props.queue = append(m.props.queue, pendingProposal{seq: m.askSeq})
	m.waitMerge("t_2", "")
	if id, ok := m.mergeTarget(); !ok || id != "t_1" {
		t.Errorf("oldest: %s %v", id, ok)
	}
	m.dropMerge("t_1")
	if _, ok := m.mergeTarget(); ok {
		t.Error("the proposal is older")
	}
	m.chats["t_2"] = &chat{}
	m.moons = append(m.moons, newTask("t_2", "moon-b-dev", "reported"))
	m.SelectMoon("t_2")
	if id, ok := m.mergeTarget(); !ok || id != "t_2" {
		t.Errorf("open chat: %s %v", id, ok)
	}
}

// US-41: the status bar says the run answers approvals at once, and what
// auto-approve did reaches the chat that delegated the task.
func TestAutoApproveStatusAndNotes(t *testing.T) {
	d := &fakeDelegator{}
	m, _ := delegateModel(d)
	WithAutoApprove()(m)
	WithAttached("me@vps")(m)
	m.Update(taskUpdateMsg{TaskUpdate{ID: "t_aaaaaaaaaaaa", Moon: "moon-b-dev", Status: "approved", Chat: "moon-a-ui",
		Note: "auto-approved: merge merge task t_aaaaaaaaaaaa (moon-b-dev): add a page\ntask t_aaaaaaaaaaaa is merged into main (abcdef1)"}})
	golden.RequireEqual(t, frame(m))
	if got := entriesText(m.chats["moon-a-ui"]); !strings.Contains(got, "auto-approved: merge") {
		t.Errorf("chat %q", got)
	}
}

// US-50: /resolve names the task (or runs in its chat) and, with @moon,
// the resolver's template; the resolver's chat opens.
func TestResolveCommand(t *testing.T) {
	d := &fakeDelegator{tasks: []Moon{newTask("t_aaaaaaaaaaaa", "moon-a-ui", "reported")}}
	m, _ := delegateModel(d)
	run := func(line string) {
		m.ta.Reset()
		typeText(m, line)
		_, cmd := m.Update(press("enter"))
		runAfter(m, cmd)
	}
	run("/resolve @moon-a-ui")
	if got := entriesText(m.chats["moon-a-ui"]); !strings.Contains(got, "open a task's chat, or name the task") || len(d.done) != 0 {
		t.Errorf("no task: %q %v", got, d.done)
	}
	run("/resolve t_aaaaaaaaaaaa @moon-a-ui")
	if m.currentName() != "t_5e5e5e5e5e5e" || !strings.Contains(entriesText(m.chats["moon-a-ui"]), "task t_5e5e5e5e5e5e started") {
		t.Errorf("current %s, chat %q", m.currentName(), entriesText(m.chats["moon-a-ui"]))
	}
	m.SelectMoon("t_aaaaaaaaaaaa")
	run("/resolve")
	if strings.Join(d.done, ",") != "resolve t_aaaaaaaaaaaa moon-a-ui,resolve t_aaaaaaaaaaaa " {
		t.Errorf("done %q", d.done)
	}
	d.err = errors.New("not_resolvable: task t_aaaaaaaaaaaa is reported and conflicted 0")
	m.SelectMoon("t_aaaaaaaaaaaa")
	run("/resolve")
	if got := entriesText(m.chats["t_aaaaaaaaaaaa"]); !strings.Contains(got, "not_resolvable") {
		t.Errorf("chat %q", got)
	}
}

// US-33: /delegate --on <host> picks a worker; --on needs a host.
func TestOnArg(t *testing.T) {
	for _, c := range []struct {
		args       []string
		host, rest string
		ok         bool
	}{
		{[]string{"@moon-b", "--on", "box", "--prompt", "x"}, "box", "@moon-b --prompt x", true},
		{[]string{"@moon-b", "fix", "it"}, "", "@moon-b fix it", true},
		{[]string{"@moon-b", "--on"}, "", "", false},
		{[]string{"@moon-b", "--on", "a", "--on", "b", "x"}, "", "", false},
	} {
		host, rest, ok := onArg(c.args)
		if host != c.host || strings.Join(rest, " ") != c.rest || ok != c.ok {
			t.Errorf("%v: %q %q %v", c.args, host, rest, ok)
		}
	}
}
