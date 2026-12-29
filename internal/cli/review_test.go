package cli

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// gitFiles is what git keeps for the project, with its content.
func gitFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(filepath.Join(root, ".git"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		out[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Mission-control US-3 through the app: the review shows what approving
// brings in and where, changes nothing, and what it showed can be approved.
func TestReviewTaskThroughTheApp(t *testing.T) {
	ta := newTaskApp(t)
	root, ctx := ta.env.Cwd, context.Background()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	_, d, closeApp := ta.open()
	defer closeApp()
	start := func(prompt string) (string, string) {
		t.Helper()
		m, _, err := d.Delegate(ctx, "dev", prompt, "dev")
		if err != nil {
			t.Fatal(err)
		}
		drainMoon(m)
		if u := ta.report(d, m.Name()); !u.Pending {
			t.Fatalf("not waiting: %+v", u)
		}
		return m.Name(), tui.FactsOf(m).Commit
	}
	id, commit := start("first")
	second, _ := start("second")
	rv := d.(tui.Reviewer)
	review := func(id string) mission.TaskReview {
		t.Helper()
		v, err := rv.ReviewTask(ctx, mission.ReviewRequest{Task: id})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	before := gitFiles(t, root)
	v := review(id)
	if !v.CanApprove() || v.Commit != commit || v.Commits != 1 || v.Into.Commit != git("rev-parse", "HEAD") || v.Trial != mission.TrialClean ||
		v.TotalFiles != 1 || len(v.Files) != 1 || v.Files[0].Path != "a.txt" || v.Added != 1 || v.Report == "" {
		t.Fatalf("%+v", v)
	}
	p, err := rv.ReviewTask(ctx, mission.ReviewRequest{Task: id, Path: "a.txt", Commit: commit})
	if err != nil || p.Patch == nil || !strings.Contains(p.Patch.Text, "+task") || !p.Patch.Complete || p.CanApprove() {
		t.Fatalf("%+v %v", p, err)
	}
	if !reflect.DeepEqual(before, gitFiles(t, root)) {
		t.Error("the review changed the repository")
	}
	if _, err := os.Stat(filepath.Join(root, ".moons", "state", "runs")); err == nil {
		t.Error("the review was saved as a run")
	}
	if p, err := d.(tui.Reporter).TaskReport(ctx, mission.ReportRequest{Task: id}); err != nil || p.Text != v.Report || p.Partial || p.At.IsZero() {
		t.Errorf("report %+v %v", p, err)
	}
	for name, q := range map[string]mission.ReviewRequest{
		"another commit": {Task: id, Path: "a.txt", Commit: v.Into.Commit},
		"no commit":      {Task: id, Path: "a.txt"},
		"another file":   {Task: id, Path: "../secret", Commit: commit},
		"no task":        {Task: "t_000000000000"},
	} {
		if v, err := rv.ReviewTask(ctx, q); err == nil {
			t.Errorf("%s: %+v", name, v)
		}
	}

	// The first merge moves the branch, so the second's review is old.
	old := review(second)
	if m, err := rv.ApproveInto(ctx, id, v.Commit, v.Into, ""); err != nil || m.Commit != git("rev-parse", "HEAD") {
		t.Fatalf("%+v %v", m, err)
	}
	if _, err := rv.ApproveInto(ctx, second, old.Commit, old.Into, ""); err == nil || !strings.HasPrefix(err.Error(), "target_moved") {
		t.Fatalf("%v", err)
	}
	// The same line changed on both sides: said, and not a blocker.
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("main\nmine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("commit", "-qam", "mine")
	if v := review(second); v.Trial != mission.TrialConflicts || len(v.Conflicts) != 1 || v.Conflicts[0] != "a.txt" || !v.CanApprove() {
		t.Errorf("%+v", v)
	}
	if git("status", "--porcelain", "--untracked-files=no") != "" {
		t.Error("the trial touched the files")
	}
}
