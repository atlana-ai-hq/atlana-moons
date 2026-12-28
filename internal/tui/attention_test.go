package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
)

func lit(m *Model) string { return ansi.Strip(m.Render()) + "\n" }

// A finished task's chat says that it waits for a review, in both views, and
// the card goes once it is answered.
func TestTaskChatSaysItWaits(t *testing.T) {
	m, _, _ := team(t, 80, 24)
	keys(m, "c")
	m.SelectMoon("t_aaaaaaaaaaaa")
	for range 30 {
		m.note("t_aaaaaaaaaaaa", roleNote, "a line of the report")
	}
	m.refresh()
	out := frame(m)
	golden.RequireEqual(t, out)
	if i, j := strings.LastIndex(out, "a line of the report"), strings.Index(out, "Ready for your review"); i < 0 || j < i {
		t.Fatalf("the card covers the end:\n%s", out)
	}
	keys(m, "pgup")
	if strings.Contains(frame(m), "Ready for your review") {
		t.Error("it covers what is read further up")
	}
	keys(m, "pgdown", "pgdown", "pgdown", "pgdown")
	if err := m.runCommand("/ui classic"); err != nil {
		t.Fatal(err)
	}
	if out := frame(m); !strings.Contains(out, "Ready for your review") || !strings.Contains(out, "/approve or /reject") {
		t.Fatalf("classic:\n%s", out)
	}
	m.dropMerge("t_aaaaaaaaaaaa")
	m.Update(frameMsg{})
	if strings.Contains(frame(m), "Ready for your review") || m.cardH != 0 {
		t.Error("answered, and still there")
	}
}

// A decision that comes in elsewhere shows a toast, which takes no key, never
// covers an open decision, and goes when it is over or answered.
func TestToastForANewDecision(t *testing.T) {
	ans := &answers{}
	m, _, _ := team(t, 80, 24)
	m.Update(toastDoneMsg{m.toastN})
	keys(m, "c")
	m.SelectMoon("sentry")
	typeText(m, "hello")
	m.Update(permEv("go-engineer", ans.perm("Bash", "make deploy")))
	out := lit(m)
	golden.RequireEqual(t, out)
	typeText(m, "y")
	m.Update(press("tab"))
	if len(ans.list()) != 0 || m.ta.Value() != "helloy" {
		t.Errorf("the toast took a key: %v, %q", ans.list(), m.ta.Value())
	}
	n := m.toastN
	m.Update(toastDoneMsg{n - 1})
	if !strings.Contains(lit(m), "Your answer is needed") {
		t.Error("an older toast's end closed it")
	}
	keys(m, "shift+tab")
	m.shell.mainFocus, m.shell.mainKey = true, keyDecision+"t_aaaaaaaaaaaa"
	if !strings.Contains(lit(m), "Your answer is needed") {
		t.Error("not over Mission")
	}
	keys(m, "enter")
	if strings.Contains(lit(m), "Your answer is needed") {
		t.Error("it covers a decision")
	}
	keys(m, "esc")
	gone := m.toast.seq
	m.Update(ev("go-engineer", moon.EventCancelled, ""))
	if m.toast.seq == gone {
		t.Error("the question is gone, and its toast isn't")
	}
	m.Update(permEv("go-engineer", ans.perm("Bash", "ls")))
	m.Update(toastDoneMsg{m.toastN})
	if strings.Contains(lit(m), "Your answer is needed") {
		t.Error("its time is over")
	}
	// A question in the open chat has its card and no toast.
	keys(m, "c")
	m.SelectMoon("sentry")
	m.Update(permEv("sentry", ans.perm("Bash", "ls")))
	if m.toast.seq != 0 || strings.Count(lit(m), "Your answer is needed") != 1 {
		t.Errorf("open chat:\n%s", lit(m))
	}
}

// What still waits is told again: when another decision was answered, and once
// a minute after that, until nothing waits.
func TestToastComesBackForWhatStillWaits(t *testing.T) {
	m, _, _ := team(t, 120, 40)
	m.Update(toastDoneMsg{m.toastN})
	if strings.Contains(lit(m), "Your answer is needed") {
		t.Fatal("its time is over")
	}
	m.Update(toastAgainMsg{m.toastN - 1})
	if m.toast.seq != 0 {
		t.Error("an older reminder showed")
	}
	m.Update(toastAgainMsg{m.toastN})
	first := m.missionState().Decisions[0]
	if m.toast.d.ID != first.ID || !strings.Contains(lit(m), "Your answer is needed") {
		t.Fatalf("a minute later, not %q:\n%s", first.ID, lit(m))
	}
	m.Update(toastDoneMsg{m.toastN})
	m.Update(ev("t_bbbbbbbbbbbb", moon.EventCancelled, "")) // its question is over
	next := m.missionState().Decisions[0]
	if next.ID == first.ID || m.toast.d.ID != next.ID {
		t.Fatalf("another one was answered: %q, not %q", m.toast.d.ID, next.ID)
	}
	// Only what waits elsewhere: the open chat has its card.
	keys(m, "c")
	m.SelectMoon("t_aaaaaaaaaaaa")
	m.plans = nil
	m.Update(frameMsg{})
	if len(m.missionState().Decisions) != 1 || m.toast.seq != 0 {
		t.Errorf("a toast over its own card: %+v", m.toast)
	}
	m.SelectMoon("sentry")
	m.Update(toastAgainMsg{m.toastN})
	if m.toast.d.ID != "t_aaaaaaaaaaaa" {
		t.Error("it left the chat, and no reminder came")
	}
	m.dropMerge("t_aaaaaaaaaaaa")
	n := m.toastN
	m.Update(frameMsg{})
	m.Update(toastDoneMsg{n})
	if m.toast.seq != 0 || m.toastN != n {
		t.Error("nothing waits, and it goes on")
	}
}

type factsTask struct {
	fakeTask
	f mission.TaskFacts
}

func (f factsTask) TaskFacts() mission.TaskFacts { return f.f }

// Two reviews from one moon say what each task did.
func TestReviewsSayWhatTheTaskDid(t *testing.T) {
	for _, r := range []struct {
		f    mission.TaskFacts
		want string
	}{
		{mission.TaskFacts{File: "docs/a.md", Files: 1, Request: "Add a line\x1b[2J"}, "docs/a.md · Add a line"},
		{mission.TaskFacts{File: "docs/a.md", Files: 3}, "docs/a.md and 2 more"},
		{mission.TaskFacts{Unchanged: true, Request: "Run it"}, "no files changed · Run it"},
		{mission.TaskFacts{Request: "Run it"}, "Run it"},
	} {
		task := newTask("t_dddddddddddd", "go-engineer", "reported")
		m, _, _ := team(t, 160, 48)
		m.Update(taskUpdateMsg{TaskUpdate{ID: "t_dddddddddddd", Moon: "go-engineer", Status: "reported", Pending: true, Task: factsTask{task, r.f}, Facts: r.f}})
		if out := lit(m); strings.Count(out, r.want) != 2 || strings.Contains(out, "[2J") { // the list and the toast
			t.Errorf("no %q twice:\n%s", r.want, out)
		}
	}
}

// Back in Mission what waits is selected, so Enter opens it.
func TestBackToMissionOnWhatWaits(t *testing.T) {
	m, _, _ := team(t, 80, 24)
	keys(m, "c")
	m.SelectMoon("t_aaaaaaaaaaaa")
	keys(m, "shift+tab", "enter")
	if l := m.shell.top(); l == nil || l.panel == nil || l.panel.d.ID != "t_aaaaaaaaaaaa" {
		t.Fatalf("Enter:\n%s", frame(m))
	}
	keys(m, "esc", "tab", "c")
	m.SelectMoon("sentry") // nothing waits there: the oldest one
	keys(m, "shift+tab")
	if first := m.missionState().Decisions[0].ID; !m.shell.mainFocus || m.shell.mainKey != keyDecision+first {
		t.Errorf("selected %q, not %q", m.shell.mainKey, first)
	}
}

// Mission starts with the focus in the sidebar, on its own row. Enter goes from
// there to the decision marked as next, and a second one opens it.
func TestEnterGoesToTheNextDecision(t *testing.T) {
	m, _, d := team(t, 120, 40)
	first := m.missionState().Decisions[0].ID
	keys(m, "enter")
	if !m.shell.mainFocus || m.shell.mainKey != keyDecision+first || m.shell.top() != nil {
		t.Fatalf("selected %q:\n%s", m.shell.mainKey, frame(m))
	}
	keys(m, "enter")
	if l := m.shell.top(); l == nil || l.panel == nil || l.panel.d.ID != first {
		t.Fatalf("Enter:\n%s", frame(m))
	}
	keys(m, "enter") // Back
	if len(d.done) != 0 {
		t.Errorf("answered %v", d.done)
	}
}

// A late answer starts the quiet time over, and names the tool that runs now.
func TestAnswerRestartsTheQuietTime(t *testing.T) {
	for _, r := range []struct {
		button, want string
	}{{buttonYes, "Bash for 5 s"}, {buttonNo, "working, no output yet"}} {
		m, _, d := team(t, 160, 48)
		id := ""
		for _, w := range m.missionState().Decisions {
			if w.Kind == mission.DecidePermission {
				id = w.ID
			}
		}
		at := m.now().Add(10 * time.Minute)
		m.now = func() time.Time { return at }
		open(m, id)
		to(t, m, r.button)
		act(m, "enter")
		d.tasks[1].(interface{ setState(moon.State) }).setState(moon.Running)
		at = at.Add(5 * time.Second)
		if out := frame(m); !strings.Contains(out, r.want) || strings.Contains(out, "no events for") {
			t.Errorf("%s:\n%s", r.button, out)
		}
	}
}

// The card stays when the window gets shorter, in the chat or while Mission
// covers it, and still hides while the person reads further up.
func TestCardStaysInAShorterWindow(t *testing.T) {
	const card = "Ready for your review"
	for _, classic := range []bool{true, false} {
		m, _, _ := team(t, 100, 40)
		keys(m, "c")
		m.SelectMoon("t_aaaaaaaaaaaa")
		for range 60 {
			m.note("t_aaaaaaaaaaaa", roleNote, "a line of the report")
		}
		m.refresh()
		if classic {
			if err := m.runCommand("/ui classic"); err != nil {
				t.Fatal(err)
			}
		}
		size := func(h int) { m.Update(tea.WindowSizeMsg{Width: 100, Height: h}) }
		for _, h := range []int{28, 24, 40, 28} {
			size(h)
			if !strings.Contains(frame(m), card) {
				t.Errorf("classic %v: no card at height %d", classic, h)
			}
		}
		keys(m, "pgup")
		size(24)
		if strings.Contains(frame(m), card) {
			t.Errorf("classic %v: resizing moved a chat that was scrolled up", classic)
		}
	}
	m, _, _ := team(t, 100, 40)
	keys(m, "c")
	m.SelectMoon("t_aaaaaaaaaaaa")
	for range 60 {
		m.note("t_aaaaaaaaaaaa", roleNote, "a line of the report")
	}
	m.refresh()
	keys(m, "shift+tab")
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	keys(m, "c")
	if !strings.Contains(frame(m), card) {
		t.Errorf("no card after Mission:\n%s", frame(m))
	}
}
