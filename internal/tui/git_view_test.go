package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// gitReader answers from pages, by task, path and offset.
type gitReader struct {
	*fakeDelegator
	pages map[string]mission.GitPage
	asked []mission.GitRequest
	err   error
}

func (g *gitReader) Git(_ context.Context, q mission.GitRequest) (mission.GitPage, error) {
	g.asked = append(g.asked, q)
	if g.err != nil {
		return mission.GitPage{}, g.err
	}
	p, ok := g.pages[fmt.Sprintf("%s|%s|%d", q.Task, q.Path, q.Offset)]
	if !ok {
		return p, errors.New("no such page")
	}
	return p, nil
}

const headA, headB = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func gitProject() mission.GitPage {
	one, two := 1, 2
	return mission.GitPage{Head: headA, Branch: "main", Into: mission.Target{Branch: "origin/main"}, Ahead: &two, Behind: &one,
		Uncommitted: &mission.GitFiles{Total: 3, Added: 6, Deleted: 2, Next: 2, Version: "v", Files: []mission.ReviewFile{
			{Path: "web/login.go", Status: "M", Added: 5, Deleted: 2}, {Path: "logo\x1b[2J\n.png", Status: "A", Binary: true}}},
		Names: []string{"notes.txt"}, TotalNames: 1,
		Tasks:   []mission.GitTask{{Task: reviewed, Moon: "go-engineer", Commit: headB}},
		Commits: []mission.GitCommit{{Commit: headA, At: clock10, Author: "Ana", Subject: "Add the login page"}, {Commit: headB, At: clock10.Add(-time.Hour), Author: "Ana", Subject: "Start"}}, MoreCommits: true}
}

func gitTaskPage() mission.GitPage {
	one, none := 1, 0
	f := mission.ReviewFile{Path: "web/login.go", Status: "M", Added: 1, Deleted: 1}
	return mission.GitPage{Head: headB, Branch: "moons/task-" + reviewed, Into: mission.Target{Branch: "main", Commit: headA}, Ahead: &one, Behind: &none, Moon: "go-engineer",
		Recorded: headA, Committed: &mission.GitFiles{Total: 1, Added: 1, Deleted: 1, Files: []mission.ReviewFile{f}},
		Commits: []mission.GitCommit{{Commit: headB, At: clock10, Author: "moons", Subject: "Work"}}, FiltersOff: []string{"lfs"}}
}

func patchOf(text string, next int) mission.GitPage {
	return mission.GitPage{Head: headA, Version: "p1", Next: next, Patch: &mission.ReviewPatch{ReviewFile: mission.ReviewFile{Path: "web/login.go", Status: "M", Added: 5, Deleted: 2}, Text: text, Bytes: len(text), Complete: true}}
}

func gitTeam(t *testing.T, w, h int) (*Model, *gitReader) {
	t.Helper()
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })
	m, _, d := team(t, w, h)
	g := &gitReader{fakeDelegator: d, pages: map[string]mission.GitPage{
		"||0":             gitProject(),
		"|web/login.go|0": patchOf("@@ -1,2 +1,2 @@\n-old\n+new\n same\n", 0),
		reviewed + "||0":  gitTaskPage(),
	}}
	m.tasks = g
	return m, g
}

func TestGitFrames(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.English, i18n.Portuguese} {
		i18n.Set(lang)
		t.Cleanup(func() { i18n.Set(i18n.English) })
		for _, s := range shellSizes {
			name := fmt.Sprintf("%s-%dx%d", lang, s[0], s[1])
			m, _ := gitTeam(t, s[0], s[1])
			check := func(part string) {
				t.Run(name+part, func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
			}
			hit(m, "g")
			check("-project")
			hit(m, "enter")
			check("-patch")
			hit(m, "esc", "down", "down", "down", "down", "enter")
			check("-task")
		}
	}
}

func TestGitMovesAndGoesBack(t *testing.T) {
	m, g := gitTeam(t, 80, 16)
	m.shell.sideKey = keyAgent + reviewed
	hit(m, "enter", "tab", "enter")
	if l := m.shell.top(); l.kind != layerGit || l.git.task != reviewed {
		t.Fatalf("the button of a task's details: %+v", l)
	}
	hit(m, "esc")
	if l := m.shell.top(); l == nil || l.focus != buttonGit {
		t.Fatalf("Esc goes back to the details: %+v", l)
	}
	hit(m, "esc", "g", "end")
	v := m.shell.top().git
	if out := frame(m); !strings.Contains(out, "› bbbbbbb") {
		t.Fatalf("End shows the last row:\n%s", out)
	}
	if v.sel != gitCommit+headB || v.top == 0 {
		t.Fatalf("End: %q %d", v.sel, v.top)
	}
	n := len(g.asked)
	hit(m, "enter")
	if m.shell.top().git != v || len(g.asked) != n {
		t.Error("a commit has nothing more to open")
	}
	hit(m, "up", "up") // the task
	hit(m, "enter")
	if l := m.shell.top(); l.git.task != reviewed {
		t.Fatalf("%+v", l)
	}
	hit(m, "esc")
	if l := m.shell.top(); l.git != v || v.sel != gitTask+reviewed {
		t.Error("Esc goes back to the same row")
	}
	hit(m, "home")
	frame(m)
	hit(m, "g")
	if v.top != 0 || m.shell.top() != nil {
		t.Error("g closes it")
	}
	// A moon that isn't a task has no branch.
	m.shell.sideKey = keyAgent + "tech-lead"
	hit(m, "enter")
	if len(m.layerButtons(*m.shell.top())) != 1 {
		t.Error("only a task has the button")
	}
}

func TestGitListReadsOn(t *testing.T) {
	m, g := gitTeam(t, 80, 24)
	g.pages["||2"] = mission.GitPage{Head: headA, Files: &mission.GitFiles{Total: 3, Files: []mission.ReviewFile{{Path: "last.go", Status: "D", Deleted: 9}}, Version: "v"}}
	hit(m, "g", "down", "down", "enter")
	if q := g.asked[len(g.asked)-1]; q != (mission.GitRequest{Uncommitted: true, Offset: 2, Head: headA, Version: "v"}) {
		t.Fatalf("%+v", q)
	}
	out := frame(m)
	if !strings.Contains(out, "› D last.go") || strings.Contains(out, "… more files") {
		t.Errorf("the next page:\n%s", out)
	}
	// r reads it all again, and the selection stays where it can.
	hit(m, "up", "r")
	if v := m.shell.top().git; len(g.asked) != 3 || !strings.Contains(v.sel, ".png") || len(v.page.Uncommitted.Files) == 0 {
		t.Errorf("asked %d times, on %q", len(g.asked), v.sel)
	}
}

func TestGitThatMoves(t *testing.T) {
	m, g := gitTeam(t, 80, 24)
	g.pages["|web/login.go|0"] = patchOf(strings.Repeat("+first\n", 40), 280)
	other := patchOf("+second\n", 0)
	other.Version = "p2"
	g.pages["|web/login.go|280"] = other
	hit(m, "g", "enter", "end")
	if q := g.asked[len(g.asked)-1]; q != (mission.GitRequest{Uncommitted: true, Path: "web/login.go", Offset: 280, Head: headA, Version: "p1"}) {
		t.Fatalf("%+v", q)
	}
	if out := frame(m); !strings.Contains(out, "The file changed while you read it") || !strings.Contains(out, "+second") || strings.Contains(out, "+first") {
		t.Errorf("two patches mixed:\n%s", out)
	}
	hit(m, "esc")

	now := gitProject()
	now.Moved, now.Head, now.Branch = true, headB, "other"
	g.pages["|web/login.go|0"] = now
	hit(m, "enter")
	if l, out := m.shell.top(), frame(m); l.kind != layerGit || !strings.Contains(out, "The branch or the files changed") || !strings.Contains(out, "other (bbbbbbb)") {
		t.Errorf("moved:\n%s", out)
	}
	hit(m, "r")
	if strings.Contains(frame(m), "The branch or the files changed") {
		t.Error("a refresh is not a surprise")
	}

	g.err = errors.New("not_a_git_repo: no\x1b[2J git")
	hit(m, "r")
	if out := frame(m); !strings.Contains(out, "not_a_git_repo: no git") || !strings.Contains(out, "web/login.go") {
		t.Errorf("an error keeps what there was:\n%s", out)
	}
	gen := m.shell.top().git.gen
	hit(m, "esc")
	m.Update(gitMsg{gen: gen, page: now})
	if m.shell.top() != nil {
		t.Error("an answer after closing does nothing")
	}
}

func TestGitSaysWhatIsMissing(t *testing.T) {
	m, g := gitTeam(t, 120, 40)
	g.pages["||0"] = mission.GitPage{Branch: "main", Names: []string{"a.txt"}, TotalNames: 260}
	hit(m, "g")
	if out := frame(m); !strings.Contains(out, "has no commit yet") || !strings.Contains(out, "? a.txt") || !strings.Contains(out, "names only: 260 · not listed: 259") {
		t.Errorf("no commit:\n%s", out)
	}
	g.pages["||0"] = mission.GitPage{Head: headA, Uncommitted: &mission.GitFiles{}}
	hit(m, "r")
	if out := frame(m); !strings.Contains(out, "no branch (aaaaaaa)") || !strings.Contains(out, "no upstream") || !strings.Contains(out, "Uncommitted changes: 0") {
		t.Errorf("detached:\n%s", out)
	}
	m.tasks = g.fakeDelegator
	hit(m, "r")
	if !strings.Contains(frame(m), "this session can't read Git") {
		t.Error("a session without Git")
	}
}
