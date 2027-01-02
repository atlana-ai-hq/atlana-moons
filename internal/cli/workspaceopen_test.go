//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui/tuitest"
)

// openScreen runs `moons workspace open` on a test terminal until use ends.
func openScreen(t *testing.T, env Env, use func(x *tuitest.Terminal)) {
	t.Helper()
	a := &App{Env: env, Stdout: &syncBuf{}, Stderr: &syncBuf{}}
	a.RunProgram = func(m tea.Model) error {
		x := tuitest.NewWorkspace(t, m.(*tui.Workspace))
		x.Size(120, 40)
		use(x)
		return nil
	}
	if code := a.Run([]string{"--lang", "en", "workspace", "open"}); code != ExitOK {
		t.Fatalf("open: %d %s", code, a.Stderr)
	}
}

// Real servers: both projects' dev asks the same question. Answering the one
// of project two lets only that task go on, and its merge reaches only two.
func TestWorkspaceScreen(t *testing.T) {
	env, root := twoProjects(t)
	for _, p := range []string{"one", "two"} {
		put(t, filepath.Join(root, p), map[string]string{".moons/moons/dev/moon.yaml": moonFile("dev", "sonnet") + "access: write\nscripts:\n  - {name: made, run: sh -c 'echo script > made.txt'}\n"})
		gitIn(t, filepath.Join(root, p), "commit", "-qam", "a script")
	}
	s := startWorkspace(t, env, bothRun)
	id := startGoal(t, env, root, goalHead+"steps:\n  first: {moon: one/dev, prompt: write a.txt first}\n  second: {moon: two/dev, prompt: write a.txt second}\n")
	openScreen(t, env, func(x *tuitest.Terminal) {
		x.Shows("Workspace w", "it has no moons", "main · moons: 1", "Rename it · 0 of 2 steps")
		x.Until("both ask once", func(s string) bool {
			return strings.Contains(s, "[! 2 waiting for you]") && strings.Count(s, "Allow a script") == 2
		})
		x.Open("two")
		x.Shows("project two (main)", "[! 1 waiting for you]")
		x.Press("Allow until it changes")
		x.Until("the merge waits", func(s string) bool { return strings.Contains(s, "Review task") })
		if st := stepOf(t, env, id, "first"); st.State != stepWorking {
			t.Errorf("one went on too: %+v", st)
		}
		x.Key(tea.KeyEsc)
		x.Key(tea.KeyEsc)
		x.Shows("Workspace w", "second · two/dev · to approve")
		x.Open("second")
		x.Shows("project two (main)")
		x.Press("Approve")
		x.Shows("is merged into main")
		if !made(root, "two") || made(root, "one") { // what the script wrote is the work
			t.Errorf("two: %v, one: %v", made(root, "two"), made(root, "one"))
		}
		x.Key(tea.KeyEsc)
		x.Key(tea.KeyEsc)
		x.Shows("1 of 2 steps", "[! 1 waiting for you]")
		s.shutdown(t) // while it is open
		x.Shows("not connected", "no decision listed")
	})
	if st := stepOf(t, env, id, "second"); st.State != stepDone {
		t.Errorf("second: %+v", st)
	}
}

// Leaving the screen with a question open leaves the work as it was.
func TestWorkspaceScreenLeavesWork(t *testing.T) {
	env, _ := twoProjects(t)
	startWorkspace(t, env, bothRun)
	ref := delegate(t, env, "one/dev", "wait")
	waitStatus(t, env, ref, "working")
	openScreen(t, env, func(x *tuitest.Terminal) {
		x.Shows("working: 1")
		x.Open("one")
		x.Shows("project one (main)", "Active tasks [1]")
	})
	waitStatus(t, env, ref, "working")
	refused(t, env, "usage: moons workspace open", "open", "now")
}

func made(root, project string) bool {
	_, err := os.Stat(filepath.Join(root, project, "made.txt"))
	return err == nil
}
