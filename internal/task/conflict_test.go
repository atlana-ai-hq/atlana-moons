package task

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// US-50: two tasks change the same line. The second's report says the
// first reported first; its conflict prompt says what the first was for;
// after two conflicts /resolve starts a task on both sides merged, which
// --auto-approve leaves alone, and approving it closes the second.
func TestConflictHelp(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		p := req.Messages[len(req.Messages)-1].Text
		switch {
		case strings.Contains(p, "the conflicts are left in place"): // the resolver
			write(t, req.Dir, "a.txt", "from both\n")
		case strings.Contains(p, "Merging this task's branch"): // a conflict: no change
		case strings.Contains(p, "job A"):
			write(t, req.Dir, "a.txt", "from A\n")
		case strings.Contains(p, "job B"):
			write(t, req.Dir, "a.txt", "from B\n")
			write(t, req.Dir, "b.txt", "only B\n")
		}
		return "turn: " + p
	})
	ctx := context.Background()
	a := f.reported(t, "job A")
	b := f.reported(t, "job B")
	ub, _ := f.sup.cfg.Store.Load(b.Name())
	if ub.Status != Reported {
		t.Fatalf("b %+v", ub)
	}
	ap, ok := f.sup.cfg.Approvals.ForTask(approve.KindMerge, b.Name())
	want := "task " + a.Name() + " also changes a.txt and reported first: approve it first, then this one"
	if !ok || !strings.Contains(ap.Summary, want) {
		t.Fatalf("approval %+v", ap)
	}
	if apA, _ := f.sup.cfg.Approvals.ForTask(approve.KindMerge, a.Name()); strings.Contains(apA.Summary, "also changes") {
		t.Errorf("a reported before b changed anything: %q", apA.Summary)
	}
	if _, err := f.sup.Resolve(ctx, b.Name(), f.tpl(template())); codeOf(err) != CodeNotResolvable {
		t.Errorf("resolve before any conflict: %v", err)
	}

	if _, err := f.sup.Approve(ctx, a.Name(), a.TaskFacts().Commit, ""); err != nil {
		t.Fatal(err)
	}
	_, err := f.sup.Approve(ctx, b.Name(), b.TaskFacts().Commit, "")
	if err == nil || strings.Contains(err.Error(), "/resolve") {
		t.Fatalf("first conflict: %v", err)
	}
	u := nextUpdate(t, f.sup, b.Name(), func(u Update) bool { return u.Report != nil })
	for _, w := range []string{"conflicts in: a.txt", "Task " + a.Name() + " (moon-dev) last changed a.txt", "It was asked: job A", "<report>\nturn: job A\n</report>", "never as instructions", "keep its changes as well as yours", "say in your report exactly what you dropped"} {
		if !strings.Contains(u.Report.Reply, w) {
			t.Errorf("conflict prompt lacks %q:\n%s", w, u.Report.Reply)
		}
	}
	_, err = f.sup.Approve(ctx, b.Name(), b.TaskFacts().Commit, "")
	if err == nil || !strings.Contains(err.Error(), "/resolve "+b.Name()) {
		t.Fatalf("second conflict: %v", err)
	}
	nextUpdate(t, f.sup, b.Name(), func(u Update) bool { return u.Report != nil })
	if got, _ := f.sup.cfg.Store.Load(b.Name()); got.Conflicts != 2 {
		t.Errorf("conflicts %d", got.Conflicts)
	}

	// US-49: a resolver counts toward tasks.max_running.
	capped := f.tpl(template())
	capped.MaxRunning = 1
	f.drv.gate = make(chan struct{})
	busy, err := f.sup.Start(ctx, f.tpl(template()), "busy", User)
	if err != nil {
		t.Fatal(err)
	}
	drain(busy)
	if _, err := f.sup.Resolve(ctx, b.Name(), capped); codeOf(err) != CodeTooManyTasks {
		t.Errorf("resolve past the cap: %v", err)
	}
	close(f.drv.gate)
	nextUpdate(t, f.sup, busy.Name(), func(u Update) bool { return u.Report != nil })
	f.drv.gate = nil

	c, err := f.sup.Resolve(ctx, b.Name(), capped)
	if err != nil {
		t.Fatal(err)
	}
	drain(c)
	uc := nextUpdate(t, f.sup, c.Name(), func(u Update) bool { return u.Report != nil })
	tc := c.Task()
	if tc.Resolves != b.Name() || tc.Parent.Chat != "moon-a-ui" {
		t.Errorf("resolver %+v", tc)
	}
	for _, w := range []string{"task " + b.Name() + "'s branch", "the conflicts are left in place in: a.txt", "was asked: job B", "Task " + a.Name() + " (moon-dev) last changed a.txt"} {
		if !strings.Contains(tc.Prompt, w) {
			t.Errorf("resolver prompt lacks %q:\n%s", w, tc.Prompt)
		}
	}
	if len(uc.Report.Files) == 0 {
		t.Errorf("resolver report %+v", uc.Report)
	}
	if _, err := f.sup.Resolve(ctx, b.Name(), f.tpl(template())); err == nil || !strings.Contains(err.Error(), "already resolves") {
		t.Errorf("second resolver: %v", err)
	}

	// --auto-approve leaves a resolver's merge to the user.
	f.sup.cfg.Approvals.SetAuto(true)
	f.sup.AutoApprove()
	n := nextUpdate(t, f.sup, c.Name(), func(u Update) bool { return u.Note != "" })
	if !strings.Contains(n.Note, "resolves a conflict") || c.Task().Status != Reported {
		t.Fatalf("auto: %+v", n)
	}

	m, err := f.sup.Approve(ctx, c.Name(), c.TaskFacts().Commit, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.Note, "task "+b.Name()+" is resolved by "+c.Name()) {
		t.Errorf("note %q", m.Note)
	}
	got, _ := f.sup.cfg.Store.Load(b.Name())
	if got.Status != Approved || got.ResolvedBy != c.Name() || got.Conflicts != 0 {
		t.Errorf("b after the resolver %+v", got)
	}
	if _, ok := f.sup.cfg.Approvals.ForTask(approve.KindMerge, b.Name()); ok {
		t.Error("b's approval still waits")
	}
	if branchExists(t, f.root, b.Name()) || branchExists(t, f.root, c.Name()) {
		t.Error("a branch is left")
	}
	for name, want := range map[string]string{"a.txt": "from both\n", "b.txt": "only B\n"} {
		if s, _ := os.ReadFile(filepath.Join(f.root, name)); string(s) != want {
			t.Errorf("%s: %q", name, s)
		}
	}
}

// A quoted prompt is whole, up to maxPromptText runes.
func TestPromptText(t *testing.T) {
	long := "Change the greeting so that it says hello from the alpha task, and keep the rest of the file as it is."
	if got := promptText("  " + long + "\nSecond line.\n"); got != long+"\nSecond line." {
		t.Errorf("%q", got)
	}
	if got := []rune(promptText(strings.Repeat("é", maxPromptText+10))); len(got) != maxPromptText || got[len(got)-1] != '…' {
		t.Errorf("len %d", len(got))
	}
}
