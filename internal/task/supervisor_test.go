package task

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

// writer is a fake driver whose "model" writes files in the folder it is
// given, then replies.
type writer struct {
	mu   sync.Mutex
	reqs []provider.Request
	turn func(req provider.Request) string // writes files, returns the reply
	gate chan struct{}                     // when set, each turn waits for it
}

func (w *writer) ID() string       { return "fake" }
func (w *writer) Provider() string { return "fake" }
func (w *writer) Check(context.Context) (provider.Status, error) {
	return provider.Status{State: provider.StateConnected}, nil
}

func (w *writer) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	w.mu.Lock()
	w.reqs = append(w.reqs, req)
	w.mu.Unlock()
	ch := make(chan provider.Event)
	go func() {
		defer close(ch)
		if w.gate != nil {
			select {
			case <-w.gate:
			case <-ctx.Done():
				return
			}
		}
		reply := w.turn(req)
		if msg, ok := strings.CutPrefix(reply, "!fail "); ok {
			select {
			case ch <- provider.Event{Kind: provider.EventError, Err: &provider.Error{Code: "provider_error", Message: msg}}:
			case <-ctx.Done():
			}
			return
		}
		for _, e := range []provider.Event{
			{Kind: provider.EventTextDelta, Text: reply},
			{Kind: provider.EventUsage, Usage: &provider.Usage{In: 10, Out: 5}},
			{Kind: provider.EventDone},
		} {
			select {
			case ch <- e:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// repo makes a repository with one commit, away from the user's git config.
func repo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	dir := t.TempDir()
	gitT(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "add", ".")
	gitT(t, dir, "commit", "-qm", "first")
	return dir
}

type fixture struct {
	root, state string
	sup         *Supervisor
	drv         *writer
}

// tpl is spec run on the fixture's driver.
func (f *fixture) tpl(spec moonspec.Moon) Template {
	return Template{Spec: spec, Build: func(_ string, cfg moon.Config) (moon.Config, error) {
		cfg.Driver = f.drv
		return cfg, nil
	}}
}

func setup(t *testing.T, turn func(req provider.Request) string) *fixture {
	t.Helper()
	root := repo(t)
	state := filepath.Join(root, ".moons", "state")
	drv := &writer{turn: turn}
	trees := &worktree.Manager{Root: root, LookPath: exec.LookPath, Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, name, args...).Output()
	}}
	sup := NewSupervisor(Config{
		Store: Store{Dir: state}, Trees: trees, Alerts: state,
	})
	stopAtEnd(t, sup)
	return &fixture{root: root, state: state, sup: sup, drv: drv}
}

// stopAtEnd stops sup when the test ends, before its folders are removed.
// Work goes on after the update a test waits for: a moon writes its
// state.json after its task reports, and --auto-approve merges in the
// background. A test that ends on such an update would otherwise race the
// removal. So each moon is cancelled and waited for while its events are
// still read (emit blocks), the background work is waited for, and then sup
// stops.
func stopAtEnd(t *testing.T, sup *Supervisor) {
	t.Helper()
	t.Cleanup(func() {
		deadline := time.Now().Add(10 * time.Second)
		settle := func() {
			for _, r := range sup.Runs() {
				r.mo.Cancel()
				for busy(r.mo.State()) {
					if time.Now().After(deadline) {
						t.Errorf("task %s still %s at the end of the test", r.Name(), r.mo.State())
						return
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
		}
		settle()
		done := make(chan struct{})
		go func() { sup.bg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(time.Until(deadline)):
			t.Error("background work still running at the end of the test")
		}
		settle() // a background merge may have sent a task back to work
		sup.Stop()
	})
}

// busy is a moon state in which it may still write.
func busy(s moon.State) bool { return s == moon.Running || s == moon.WaitingApproval }

func template() moonspec.Moon {
	return moonspec.Moon{
		Name: "moon-dev", Provider: "claude", Access: provider.AccessWrite,
		Context: moonspec.Context{MaxTokens: 100000, CompactAt: 0.8, KeepRecentTurns: 2},
		Goals:   moonspec.Goals{Purpose: "Builds features.", Tasks: []string{"Write code"}},
	}
}

// wait reads the run's events until one of kind k arrives.
func wait(t *testing.T, r *Run, k moon.EventKind) moon.Event {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case e := <-r.Events():
			if e.Moon != r.Name() {
				t.Fatalf("event named %q, want %q", e.Moon, r.Name())
			}
			if e.Kind == k {
				return e
			}
			if e.Kind == moon.EventError {
				t.Fatalf("turn failed: %v", e.Err)
			}
		case <-timeout:
			t.Fatalf("no event %d", k)
		}
	}
}

// waitIdle waits for the end of the turn: the commit has run by then.
func waitIdle(t *testing.T, r *Run) {
	t.Helper()
	for {
		e := wait(t, r, moon.EventState)
		if e.State == moon.Idle {
			return
		}
	}
}

func write(t *testing.T, dir, name, s string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Two tasks of one template run at once, each in its own worktree, store and
// context; each turn's changes are committed on the task's branch.
func TestTwoParallelTasks(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		prompt := req.Messages[len(req.Messages)-1].Text
		name := "a.out"
		if strings.Contains(prompt, "second") {
			name = "b.out"
		}
		write(t, req.Dir, name, prompt+"\n")
		return "Wrote " + name + "\n\nDetails follow."
	})
	f.drv.gate = make(chan struct{})
	head := gitT(t, f.root, "rev-parse", "HEAD")
	ctx := context.Background()
	a, err := f.sup.Start(ctx, f.tpl(template()), "the first job", User)
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.sup.Start(ctx, f.tpl(template()), "the second job", User)
	if err != nil {
		t.Fatal(err)
	}
	// Both are running before either finishes.
	for _, r := range []*Run{a, b} {
		if st := r.State(); st != moon.Running {
			t.Fatalf("%s is %s, want running", r.Name(), st)
		}
	}
	close(f.drv.gate)
	waitIdle(t, a)
	waitIdle(t, b)

	if a.Name() == b.Name() || a.Tree().Path == b.Tree().Path {
		t.Fatal("the tasks share an id or a worktree")
	}
	for _, c := range []struct {
		r          *Run
		mine, not  string
		prompt     string
		wantReport string
	}{{a, "a.out", "b.out", "the first job", "Wrote a.out"}, {b, "b.out", "a.out", "the second job", "Wrote b.out"}} {
		tk := c.r.Task()
		if tk.Base != head || len(tk.Commits) != 1 || !strings.HasPrefix(tk.Report, c.wantReport) {
			t.Fatalf("%+v", tk)
		}
		dir := c.r.Tree().Dir
		if msg := gitT(t, dir, "log", "-1", "--format=%s"); msg != "task "+tk.ID+": "+c.wantReport {
			t.Errorf("commit message %q", msg)
		}
		if got := gitT(t, dir, "rev-parse", "HEAD"); got != tk.Commits[0] {
			t.Errorf("recorded %s, branch at %s", tk.Commits[0], got)
		}
		if files := gitT(t, dir, "show", "--name-only", "--format=", "HEAD"); files != c.mine {
			t.Errorf("%s committed %q", tk.ID, files)
		}
		if _, err := os.Stat(filepath.Join(dir, c.not)); !os.IsNotExist(err) {
			t.Errorf("%s sees the other task's file", tk.ID)
		}
		if st := gitT(t, dir, "status", "--porcelain"); st != "" {
			t.Errorf("left uncommitted: %q", st)
		}
		// Its own chat, in its own folder.
		saved, err := f.sup.cfg.Store.Load(tk.ID)
		if err != nil || len(saved.Commits) != 1 {
			t.Errorf("task.json: %v %+v", err, saved)
		}
		log, _ := os.ReadFile(filepath.Join(f.sup.cfg.Store.Path(tk.ID), "log.jsonl"))
		if !strings.Contains(string(log), c.prompt) || strings.Contains(string(log), map[string]string{"the first job": "the second job", "the second job": "the first job"}[c.prompt]) {
			t.Errorf("log of %s: %s", tk.ID, log)
		}
	}
	// The model was told to work in each task's worktree, with write access.
	for _, req := range f.drv.reqs {
		if req.Access != provider.AccessWrite || (req.Dir != a.Tree().Dir && req.Dir != b.Tree().Dir) {
			t.Errorf("request dir %s access %s", req.Dir, req.Access)
		}
	}
	// The main checkout is untouched.
	if gitT(t, f.root, "rev-parse", "HEAD") != head {
		t.Error("the main branch moved")
	}
	if _, err := os.Stat(filepath.Join(f.root, "a.out")); !os.IsNotExist(err) {
		t.Error("a task wrote in the main checkout")
	}
	if l := f.sup.Runs(); len(l) != 2 || l[0] != a || l[1] != b {
		t.Errorf("runs %v", l)
	}
}

func TestTurnWithoutChangesCommitsNothing(t *testing.T) {
	f := setup(t, func(provider.Request) string { return "Nothing to change." })
	r, err := f.sup.Start(context.Background(), f.tpl(template()), "look around", User)
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, r)
	if tk := r.Task(); len(tk.Commits) != 0 || tk.Report != "Nothing to change." || tk.Status != Reported {
		t.Fatalf("%+v", tk)
	}
}

const awsKey = "AKIAZ7Q3XK9W2MPLV4RB" // shaped like a real key, not one

func TestSecretPausesAndCommitsNothing(t *testing.T) {
	turns := 0
	f := setup(t, func(req provider.Request) string {
		if turns++; turns == 1 {
			write(t, req.Dir, "config.go", "const key = \""+awsKey+"\"\n")
		}
		return "Added the config."
	})
	r, err := f.sup.Start(context.Background(), f.tpl(template()), "add config", User)
	if err != nil {
		t.Fatal(err)
	}
	warn := wait(t, r, moon.EventWarning)
	if !strings.Contains(warn.Text, "is paused") || strings.Contains(warn.Text, awsKey) || !strings.Contains(warn.Text, "moons resume "+r.Name()) {
		t.Errorf("note %q", warn.Text)
	}
	waitIdle(t, r)
	tk := r.Task()
	if tk.Status != Paused || tk.ResumeTo != Working || len(tk.Commits) != 0 {
		t.Fatalf("%+v", tk)
	}
	dir := r.Tree().Dir
	if n := gitT(t, dir, "rev-list", "--count", "HEAD"); n != "1" {
		t.Errorf("%s commits on the branch", n)
	}
	// The change stays in the folder, unstaged, for the user to fix.
	if st := gitT(t, dir, "status", "--porcelain"); st != "?? config.go" {
		t.Errorf("status %q", st)
	}
	alerts, _ := watch.Last(f.state, 5)
	if len(alerts) != 1 || alerts[0].Action != watch.Paused || alerts[0].Moon != r.Name() || strings.Contains(alerts[0].Summary, awsKey) {
		t.Errorf("alerts %+v", alerts)
	}
	// Paused: no more turns until the pause ends.
	if err := r.Send(context.Background(), "go on"); err == nil || !strings.Contains(err.Error(), "moons resume "+r.Name()) {
		t.Errorf("send while paused: %v", err)
	}
	// The user fixes the file and resumes the task.
	write(t, dir, "config.go", "const key = os.Getenv(\"KEY\")\n")
	if _, err := f.sup.cfg.Store.Moon(r.Name()).Resume("moon-dev"); err != nil {
		t.Fatal(err)
	}
	if err := r.Send(context.Background(), "go on"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, r)
	if tk := r.Task(); tk.Status != Reported || len(tk.Commits) != 1 {
		t.Errorf("after resume %+v", tk)
	}
}

func TestPossibleSecretOnlyAlerts(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "auth_test.go", "var tok = \"Bearer abcdefghij0123456789KLMNOP\"\n")
		return "Added a test."
	})
	r, err := f.sup.Start(context.Background(), f.tpl(template()), "test auth", User)
	if err != nil {
		t.Fatal(err)
	}
	warn := wait(t, r, moon.EventWarning)
	if !strings.Contains(warn.Text, "possible bearer token") {
		t.Errorf("note %q", warn.Text)
	}
	waitIdle(t, r)
	if tk := r.Task(); tk.Status != Reported || len(tk.Commits) != 1 {
		t.Fatalf("%+v", tk)
	}
}

func TestCancelKeepsWorkAsWip(t *testing.T) {
	block := make(chan struct{})
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "half.txt", "half done\n")
		<-block
		return "never"
	})
	r, err := f.sup.Start(context.Background(), f.tpl(template()), "a long job", User)
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(r.Tree().Dir, "half.txt")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	go func() { time.Sleep(50 * time.Millisecond); close(block) }()
	if err := f.sup.Cancel(context.Background(), r.Name()); err != nil {
		t.Fatal(err)
	}
	tk := r.Task()
	if tk.Status != Cancelled || len(tk.Commits) != 1 {
		t.Fatalf("%+v", tk)
	}
	if msg := gitT(t, r.Tree().Dir, "log", "-1", "--format=%s"); msg != "task "+tk.ID+": wip" {
		t.Errorf("message %q", msg)
	}
	if err := r.Send(context.Background(), "more"); err == nil {
		t.Error("a cancelled task took a turn")
	}
	if err := f.sup.Cancel(context.Background(), r.Name()); !IsCode(err, CodeInvalidTransition) {
		t.Errorf("second cancel: %v", err)
	}
	if err := f.sup.Cancel(context.Background(), "t_000000000000"); !IsCode(err, CodeUnknownTask) {
		t.Errorf("unknown: %v", err)
	}
}

// A template edited after the task started doesn't change the task.
func TestSpecIsSnapshot(t *testing.T) {
	f := setup(t, func(provider.Request) string { return "ok" })
	spec := template()
	r, err := f.sup.Start(context.Background(), f.tpl(spec), "go", User)
	if err != nil {
		t.Fatal(err)
	}
	spec.Name, spec.Goals.Purpose = "renamed", "Something else."
	if got := r.Spec(); got.Name != "moon-dev" || got.Goals.Purpose != "Builds features." || r.TaskOf() != "moon-dev" {
		t.Errorf("%+v", got)
	}
	waitIdle(t, r)
}

func TestReadOnlyTemplateStillStarts(t *testing.T) {
	f := setup(t, func(provider.Request) string { return "Read it." })
	spec := template()
	spec.Access = provider.AccessRead
	if ChangesFiles(spec) {
		t.Error("read access changes files")
	}
	r, err := f.sup.Start(context.Background(), f.tpl(spec), "read the code", User)
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, r)
	if req := f.drv.reqs[0]; req.Access != provider.AccessRead || req.Dir != r.Tree().Dir {
		t.Errorf("access %s dir %s", req.Access, req.Dir)
	}
}

func TestChangesFiles(t *testing.T) {
	for _, c := range []struct {
		access, role string
		want         bool
	}{
		{"", "", false}, {"read", "", false}, {"ask", "", true}, {"write", "", true},
		{"write", "worker", true}, {"write", "watcher", false}, {"ask", "orchestrator", false},
	} {
		s := template()
		s.Access, s.Role = c.access, moonspec.Role(c.role)
		if got := ChangesFiles(s); got != c.want {
			t.Errorf("access %q role %q: %v", c.access, c.role, got)
		}
	}
}

func TestStartOutsideARepository(t *testing.T) {
	dir := t.TempDir()
	sup := NewSupervisor(Config{Store: Store{Dir: filepath.Join(dir, ".moons", "state")}, Trees: &worktree.Manager{
		Root: dir, LookPath: exec.LookPath,
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).Output()
		},
	}})
	_, err := sup.Start(context.Background(), Template{Spec: template()}, "go", User)
	var e *worktree.Error
	if !errors.As(err, &e) || e.Code != worktree.CodeNotAGitRepo {
		t.Fatalf("%v", err)
	}
	if len(sup.cfg.Store.List()) != 0 {
		t.Error("a task was saved")
	}
}

func TestCommitMessage(t *testing.T) {
	for reply, want := range map[string]string{
		"## Done\n\nMore":           "task t_1: Done",
		"\n\n  - Fixed the bug  \n": "task t_1: Fixed the bug",
		"":                          "task t_1: the prompt",
		strings.Repeat("x", 100):    "task t_1: " + strings.Repeat("x", 71) + "…",
	} {
		if got := commitMessage("t_1", reply, "the prompt\nmore"); got != want {
			t.Errorf("%q: %q", reply, got)
		}
	}
}

// US-45: a task's alerts carry its id and are heard, from its changes and
// from its turns; the watcher is looked up as the task starts.
func TestTaskAlertsAreHeard(t *testing.T) {
	turns := 0
	f := setup(t, func(req provider.Request) string {
		if turns++; turns == 1 {
			write(t, req.Dir, "config.go", "const key = \""+awsKey+"\"\n")
			return "Added the config."
		}
		return "The key was " + awsKey
	})
	heard := make(chan watch.Alert, 4)
	f.sup.cfg.Alerts = ""
	f.sup.cfg.AlertsDir = func() string { return f.state }
	f.sup.cfg.OnAlert = func(id string, a watch.Alert) {
		if id != a.Task {
			t.Errorf("id %s, alert %+v", id, a)
		}
		heard <- a
	}
	r, err := f.sup.Start(context.Background(), f.tpl(template()), "add config", User)
	if err != nil {
		t.Fatal(err)
	}
	next := func() watch.Alert {
		t.Helper()
		select {
		case a := <-heard:
			return a
		case <-time.After(5 * time.Second):
			t.Fatal("no alert heard")
		}
		return watch.Alert{}
	}
	a := next()
	if a.Task != r.Name() || a.Rule != watch.SecretLeak || a.Action != watch.Paused || strings.Contains(a.Summary, awsKey) {
		t.Fatalf("alert %+v", a)
	}
	waitIdle(t, r)
	write(t, r.Tree().Dir, "config.go", "const key = os.Getenv(\"KEY\")\n")
	if err := f.sup.Resume(r.Name()); err != nil {
		t.Fatal(err)
	}
	if err := r.Send(context.Background(), "go on"); err != nil {
		t.Fatal(err)
	}
	if a := next(); a.Task != r.Name() || a.Rule != watch.SecretLeak {
		t.Fatalf("reply alert %+v", a)
	}
	saved, _ := watch.Last(f.state, 5)
	if len(saved) != 2 || saved[0].Task != r.Name() || saved[1].Task != r.Name() {
		t.Errorf("saved %+v", saved)
	}
}
