package tui

import (
	"strings"
	"testing"
	"time"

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
	m.Update(toastDoneMsg{m.toast.seq})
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
	seq := m.toast.seq
	m.Update(toastDoneMsg{seq - 1})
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
	m.Update(ev("go-engineer", moon.EventCancelled, ""))
	if m.toast.seq != 0 {
		t.Error("the question is gone, and its toast isn't")
	}
	m.Update(permEv("go-engineer", ans.perm("Bash", "ls")))
	m.Update(toastDoneMsg{m.toast.seq})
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
