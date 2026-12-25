package cli

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// Mission-control US-4 through the app: every part of the Git view, on a
// repository that stays byte for byte the same.
func TestGitThroughTheApp(t *testing.T) {
	ta := newTaskApp(t)
	root, ctx := ta.env.Cwd, context.Background()
	gitIn := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(dir, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, d, closeApp := ta.open()
	defer closeApp()
	m, _, err := d.Delegate(ctx, "dev", "work", "dev")
	if err != nil {
		t.Fatal(err)
	}
	drainMoon(m)
	ta.report(d, m.Name())
	id, commit := m.Name(), tui.FactsOf(m).Commit

	const secret = "AKIA" + "Z3QW9LR7TN2VB8XC"
	odd := "odd \x1b[2J\nname.txt"
	write(root, odd, "one\n")
	for i := range 203 {
		write(root, fmt.Sprintf("many-%03d", i), "one\n")
	}
	gitIn(root, "add", "many-000", "many-001", odd)
	gitIn(root, "add", ".")
	gitIn(root, "commit", "-qm", "key "+secret+" \x1b[2Jdone")
	head := gitIn(root, "rev-parse", "HEAD")
	long := strings.Repeat("a line of the new text\n", 3000)
	write(root, "a.txt", long+"key "+secret+"\n")
	write(root, odd, "two\n")
	for i := range 203 {
		write(root, fmt.Sprintf("many-%03d", i), "two\n")
	}
	write(root, "zz-new.txt", "the text of an untracked file\n")
	a := &App{Env: ta.env}
	at, ok, err := a.worktrees().TaskTree(ctx, id)
	if err != nil || !ok {
		t.Fatalf("%+v %v", at, err)
	}
	tree := at.Path
	write(tree, "a.txt", "not committed\n")

	g := d.(tui.GitReader)
	read := func(q mission.GitRequest) mission.GitPage {
		t.Helper()
		p, err := g.Git(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		return p
	}
	before := everyFile(t, root)

	p := read(mission.GitRequest{})
	u := p.Uncommitted
	if p.Head != head || p.Branch == "" || p.Ahead != nil || len(p.Commits) != 2 || p.Commits[0].Commit != head || p.Committed != nil ||
		u == nil || u.Total != 205 || len(u.Files) != 200 || u.Next != 200 || p.Moved {
		t.Fatalf("%+v %+v", p, u)
	}
	if s := p.Commits[0].Subject; strings.Contains(s, secret) || strings.Contains(s, "\x1b") || !strings.Contains(s, "done") {
		t.Errorf("subject %q", s)
	}
	if len(p.Tasks) != 1 || p.Tasks[0] != (mission.GitTask{Task: id, Moon: "dev", Commit: commit}) {
		t.Errorf("tasks %+v", p.Tasks)
	}
	rest := read(mission.GitRequest{Uncommitted: true, Offset: u.Next, Head: head, Version: u.Version})
	if rest.Moved || rest.Files == nil || len(rest.Files.Files) != 5 || rest.Files.Next != 0 {
		t.Fatalf("%+v", rest)
	}
	files := append(slices.Clone(u.Files), rest.Files.Files...)
	if !slices.ContainsFunc(files, func(f mission.ReviewFile) bool { return f.Path == odd }) {
		t.Error("the odd name is missing")
	}
	if o := read(mission.GitRequest{Uncommitted: true, Path: odd, Head: head}); o.Patch == nil || !strings.Contains(o.Patch.Text, "+two") {
		t.Errorf("%+v", o)
	}
	q := mission.GitRequest{Uncommitted: true, Path: "a.txt", Head: head}
	first := read(q)
	if first.Next == 0 || first.Patch.Added != 3001 || !first.Patch.Redacted {
		t.Fatalf("%+v", first)
	}
	q.Offset, q.Version = first.Next, first.Version
	text, pg := first.Patch.Text, first
	for pg.Next != 0 {
		q.Offset = pg.Next
		if pg = read(q); pg.Version != first.Version || pg.Offset != q.Offset {
			t.Fatalf("a page of another patch: %+v", pg)
		}
		text += pg.Patch.Text
	}
	if len(text) != first.Patch.Bytes || strings.Contains(text, secret) || strings.Count(text, "+a line of the new text") != 3000 {
		t.Errorf("%d bytes of %d", len(text), first.Patch.Bytes)
	}

	k := read(mission.GitRequest{Task: id})
	if k.Head != commit || !k.Worktree || k.Moon != "dev" || k.Into.Commit != head || *k.Ahead != 1 || *k.Behind != 1 ||
		len(k.Commits) != 1 || k.Committed.Total != 1 || k.Uncommitted.Total != 1 || k.Recorded != "" || k.Tasks != nil {
		t.Fatalf("%+v\nahead %d, behind %d, %+v, %+v", k, *k.Ahead, *k.Behind, k.Committed, k.Uncommitted)
	}
	mine := read(mission.GitRequest{Task: id, Path: "a.txt", Head: commit})
	open := read(mission.GitRequest{Task: id, Uncommitted: true, Path: "a.txt", Head: commit})
	if !strings.Contains(mine.Patch.Text, "+task") || strings.Contains(mine.Patch.Text, "not committed") || !strings.Contains(open.Patch.Text, "+not committed") {
		t.Errorf("committed:\n%s\nuncommitted:\n%s", mine.Patch.Text, open.Patch.Text)
	}

	for name, q := range map[string]mission.GitRequest{
		"an untracked file":        {Uncommitted: true, Path: "zz-new.txt", Head: head},
		"a file outside":           {Uncommitted: true, Path: "../secret", Head: head},
		"an option":                {Uncommitted: true, Path: "--output=x", Head: head},
		"a page without a commit":  {Uncommitted: true, Path: "a.txt"},
		"a negative page":          {Uncommitted: true, Path: "a.txt", Head: head, Offset: -1},
		"committed in the project": {Path: "a.txt", Head: head},
		"no such task":             {Task: "t_000000000000"},
		"a task that is a path":    {Task: "../../.."},
	} {
		if p, err := g.Git(ctx, q); err == nil {
			t.Errorf("%s: %+v", name, p)
		}
	}
	if after := everyFile(t, root); !reflect.DeepEqual(before, after) {
		for f := range after {
			if before[f] != after[f] {
				t.Errorf("changed: %s", f)
			}
		}
		t.Error("the views changed the repository")
	}

	// A file that changes while its patch is read starts over.
	write(root, "a.txt", "short\n")
	if p := read(mission.GitRequest{Uncommitted: true, Path: "a.txt", Head: head, Offset: first.Next, Version: first.Version}); p.Offset != 0 || p.Version == first.Version || !strings.Contains(p.Patch.Text, "+short") {
		t.Errorf("%+v", p)
	}
	// So does a list whose files changed, and any page of a branch that moved.
	if p := read(mission.GitRequest{Uncommitted: true, Offset: 200, Head: head, Version: u.Version}); !p.Moved || p.Files != nil || p.Uncommitted == nil {
		t.Errorf("%+v", p)
	}
	gitIn(root, "checkout", "-q", "--detach")
	gitIn(root, "commit", "-qam", "moved")
	now := gitIn(root, "rev-parse", "HEAD")
	if p := read(mission.GitRequest{Uncommitted: true, Path: "a.txt", Head: head}); !p.Moved || p.Head != now || p.Patch != nil || p.Branch != "" {
		t.Errorf("%+v", p)
	}
	// Someone deleted the task's folder: its branch is still there.
	if err := os.RemoveAll(tree); err != nil {
		t.Fatal(err)
	}
	if k := read(mission.GitRequest{Task: id}); k.Worktree || k.Head != commit || k.Uncommitted != nil || k.Committed.Total != 1 {
		t.Errorf("%+v", k)
	}
}

// everyFile is every file below root, with its content and time.
func everyFile(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		out[p] = fi.ModTime().String()
		if fi.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out[p] += string(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
