package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

type knownTask struct {
	fakeTask
	facts mission.TaskFacts
}

func (k knownTask) TaskFacts() mission.TaskFacts { return k.facts }

func known(id, status, request string, age time.Duration) knownTask {
	k := knownTask{newTask(id, "moon-b-dev", status), mission.TaskFacts{Request: request, Created: time.Now().Add(-age), Commit: "c0ffee"}}
	k.pending = status == "reported"
	return k
}

// Typing a command that takes a task lists the tasks it can work on.
func TestTaskIDsAreCompleted(t *testing.T) {
	d := &fakeDelegator{tasks: []Moon{
		known("t_aaaaaaaaaaaa", "reported", "write the\nparser", 3*time.Hour),
		known("t_abbbbbbbbbbb", "reported", "fix the login", time.Hour),
		known("t_cccccccccccc", "working", "tidy the docs", time.Minute),
		known("t_dddddddddddd", "cancelled", "try again", time.Minute),
	}}
	m, _ := delegateModel(d)
	line := func(s string) string {
		m.ta.Reset()
		m.syncPalette()
		typeText(m, s)
		return frame(m)
	}
	has := func(out string, want, not []string) {
		t.Helper()
		_, list, _ := strings.Cut(out, "\n") // the sidebar cuts long IDs, so whole rows are the list's
		for _, w := range want {
			if !strings.Contains(list, w) {
				t.Errorf("lacks %q:\n%s", w, out)
			}
		}
		for _, n := range not {
			if strings.Contains(list, n) {
				t.Errorf("shows %q:\n%s", n, out)
			}
		}
	}
	has(line("/approve "), []string{"t_abbbbbbbbbbb · fix the login", "write the parser", "fill in the ID"}, []string{"tidy the docs", "try again", "›   t_"})
	if out := frame(m); strings.Index(out, "fix the login") > strings.Index(out, "write the parser") {
		t.Errorf("the newest isn't first:\n%s", out)
	}
	has(line("/approve t_ab"), []string{"›   t_abbbbbbbbbbb"}, []string{"write the parser"})
	has(line("/cancel "), []string{"tidy the docs", "fix the login"}, []string{"try again"})
	has(line("/discard "), []string{"try again"}, []string{"tidy the docs"})
	// A note, a second argument and another command have no list.
	for _, s := range []string{"/approve ship", "/reject t_aaaaaaaaaaaa t_", "/usage t_", "approve t_"} {
		has(line(s), nil, []string{"fill in the ID"})
	}

	// Enter writes the chosen ID and runs nothing; the next one runs it.
	line("/approve ")
	m.Update(keyDown)
	m.Update(keyDown)
	_, cmd := m.Update(press("enter"))
	runAfter(m, cmd)
	if v := m.ta.Value(); v != "/approve t_aaaaaaaaaaaa " || len(d.done) != 0 {
		t.Fatalf("prompt %q, done %v", v, d.done)
	}
	_, cmd = m.Update(press("enter"))
	runAfter(m, cmd)
	if got := strings.Join(d.done, ","); !strings.HasPrefix(got, "approve t_aaaaaaaaaaaa") {
		t.Fatalf("done %q", got)
	}

	// A command picked from the / list goes on to its tasks; Tab takes the first.
	line("/disc")
	m.Update(keyTab)
	has(frame(m), []string{"try again"}, nil)
	m.Update(keyTab)
	if v := m.ta.Value(); v != "/discard t_dddddddddddd " {
		t.Errorf("prompt %q", v)
	}
	// Esc closes the list and keeps the text.
	line("/cancel ")
	m.Update(press("esc"))
	has(frame(m), nil, []string{"fill in the ID"})
	if v := m.ta.Value(); v != "/cancel " {
		t.Errorf("prompt %q", v)
	}
}

// Nothing chosen: Enter runs the line as it always did, for the open chat.
func TestEnterWithoutAChoiceRunsTheLine(t *testing.T) {
	d := &fakeDelegator{tasks: []Moon{known("t_aaaaaaaaaaaa", "reported", "one", time.Hour), known("t_bbbbbbbbbbbb", "reported", "two", time.Minute)}}
	m, _ := delegateModel(d)
	m.SelectMoon("t_aaaaaaaaaaaa")
	typeText(m, "/approve ")
	if out := frame(m); strings.Index(out, "t_aaaaaaaaaaaa · ") > strings.Index(out, "t_bbbbbbbbbbbb · ") {
		t.Errorf("the open chat's task isn't first:\n%s", out)
	}
	_, cmd := m.Update(press("enter"))
	runAfter(m, cmd)
	if got := strings.Join(d.done, ","); !strings.HasPrefix(got, "approve t_aaaaaaaaaaaa") {
		t.Fatalf("done %q", got)
	}
}
