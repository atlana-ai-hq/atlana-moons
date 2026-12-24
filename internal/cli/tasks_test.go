//go:build unix

package cli

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// US-38 through the app: /delegate's Delegator starts a task of the moon in
// the project; its script writes in the task's worktree, and the turn's
// change is committed on the task's branch. `moons pause|resume <id>` work
// on the task.
func TestDelegateThroughTheApp(t *testing.T) {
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
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner, Getenv: os.Getenv}
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"../a.txt":            "main\n",
		"moons/dev/moon.yaml": moonFile("dev", "sonnet") + "access: write\nscripts:\n  - {name: edit, run: sh -c 'echo task > a.txt'}\n",
		"moons/eye/moon.yaml": moonFile("eye", "sonnet") + "access: read\n",
	})
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-qm", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", env.Cwd}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{quiet{}}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok || s.Delegator() == nil {
		t.Fatalf("session: %s", out.String())
	}
	defer s.Close()
	go func() {
		for r := range s.Approvals().Requests() {
			r.Reply <- true
		}
	}()
	ctx := context.Background()
	d := s.Delegator()
	if _, _, err := d.Delegate(ctx, "nope", "go", "dev"); err == nil || !strings.HasPrefix(err.Error(), "unknown_moon") {
		t.Fatalf("unknown moon: %v", err)
	}
	idle := func(m tui.Moon) {
		t.Helper()
		for i := 0; m.State() != moon.Idle; i++ {
			if i == 500 {
				t.Fatalf("%s is %s", m.Name(), m.State())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	dev, note, err := d.Delegate(ctx, "dev", "change a.txt", "dev")
	if err != nil || note != "" {
		t.Fatalf("%v %q", err, note)
	}
	go func() { // what the TUI does: read the task's events
		for range dev.Events() {
		}
	}()
	time.Sleep(20 * time.Millisecond)
	idle(dev)
	id := dev.Name()
	tk, err := a.tasksDir().Load(id)
	if err != nil || tk.Moon != "dev" || len(tk.Commits) != 1 {
		t.Fatalf("%v %+v", err, tk)
	}
	if b, _ := os.ReadFile(filepath.Join(env.Cwd, "a.txt")); string(b) != "main\n" {
		t.Errorf("the main checkout changed: %q", b)
	}
	show, _ := exec.Command("git", "-C", env.Cwd, "show", task.Branch(id)+":a.txt").Output()
	if string(show) != "task\n" {
		t.Errorf("the task's branch has %q", show)
	}

	// A moon that can't change files still starts, with a note.
	ro, note, err := d.Delegate(ctx, "eye", "read a.txt", "dev")
	if err != nil || !strings.Contains(note, "access: read") {
		t.Fatalf("%v %q", err, note)
	}
	go func() {
		for range ro.Events() {
		}
	}()
	time.Sleep(20 * time.Millisecond)
	idle(ro)

	// moons pause|resume take a task id.
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"pause", id}, id + " is paused"},
		{[]string{"resume", id}, id + " can go on"},
		{[]string{"resume", id}, id + " isn't paused"},
		{[]string{"pause", "t_000000000000"}, "no task t_000000000000"},
	} {
		code, o, e := run(env, c.args...)
		if !strings.Contains(o+e, c.want) {
			t.Errorf("%v: exit %d %q %q", c.args, code, o, e)
		}
	}
}

func TestAccessNote(t *testing.T) {
	spec := func(access, role string) string {
		return accessNote(moonspec.Moon{Name: "dev", Access: access, Role: moonspec.Role(role)})
	}
	for _, c := range []struct{ access, role, want string }{
		{"write", "", ""},
		{"ask", "", ""},
		{"read", "", "`access: read`"},
		{"", "", "no access set"},
		{"ask", "watcher", "is a watcher"},
	} {
		if got := spec(c.access, c.role); (c.want == "" && got != "") || !strings.Contains(got, c.want) {
			t.Errorf("%q %q: %q", c.access, c.role, got)
		}
	}
}

// taskApp is the app on a temp git repo whose moon "dev" appends to a.txt
// each turn (US-39, US-40).
type taskApp struct {
	t   *testing.T
	env Env
}

func newTaskApp(t *testing.T) *taskApp {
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
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner, Getenv: os.Getenv}
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"../a.txt":            "main\n",
		"moons/dev/moon.yaml": moonFile("dev", "sonnet") + "access: write\nscripts:\n  - {name: edit, run: sh -c 'echo task >> a.txt'}\n",
	})
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-qm", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", env.Cwd}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	return &taskApp{t: t, env: env}
}

// open starts a local session, as the TUI does.
func (ta *taskApp) open() (*App, tui.Delegator, func()) {
	a, d, _, closeApp := ta.openWith(false)
	return a, d, closeApp
}

// openWith starts a local session, with --auto-approve when auto is set.
func (ta *taskApp) openWith(auto bool) (*App, tui.Delegator, *session.Local, func()) {
	t := ta.t
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: ta.env, Drivers: []provider.Driver{quiet{}}, autoApprove: auto}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	go func() {
		for r := range s.Approvals().Requests() {
			r.Reply <- true
		}
	}()
	return a, s.Delegator(), s, func() { s.Close() }
}

// report waits for task id's next report.
func (ta *taskApp) report(d tui.Delegator, id string) tui.TaskUpdate {
	t := ta.t
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case u := <-d.Updates():
			if u.ID == id && u.Report != nil {
				return u
			}
		case <-timeout:
			t.Fatalf("no report from %s", id)
		}
	}
}

func drainMoon(m tui.Moon) {
	go func() {
		for range m.Events() {
		}
	}()
}

// US-39 through the app: a task reports to the chat that delegated it, a
// cancel keeps its branch with a wip commit, /discard deletes it, and after
// a restart open tasks come back paused with their chats.
func TestFollowTasksThroughTheApp(t *testing.T) {
	ta := newTaskApp(t)
	env := ta.env
	open, report, drain := ta.open, ta.report, drainMoon
	ctx := context.Background()
	a, d, closeApp := open()
	keep, _, err := d.Delegate(ctx, "dev", "first job", "dev")
	if err != nil {
		t.Fatal(err)
	}
	drain(keep)
	u := report(d, keep.Name())
	if u.Chat != "dev" || u.Status != "reported" || u.Report.Commit == "" || len(u.Report.Files) != 1 || u.Report.Files[0] != "a.txt" {
		t.Fatalf("report %+v %+v", u, u.Report)
	}
	gone, _, err := d.Delegate(ctx, "dev", "second job", "dev")
	if err != nil {
		t.Fatal(err)
	}
	drain(gone)
	report(d, gone.Name())
	// Cancel keeps the branch; discard deletes it.
	if err := d.Discard(ctx, gone.Name()); err == nil {
		t.Fatal("discarded a task that isn't cancelled")
	}
	if err := d.Cancel(ctx, gone.Name()); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", env.Cwd, "rev-parse", "--verify", task.Branch(gone.Name())).Run(); err != nil {
		t.Fatal("cancel lost the branch")
	}
	if err := d.Discard(ctx, gone.Name()); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", env.Cwd, "rev-parse", "--verify", task.Branch(gone.Name())).Run(); err == nil {
		t.Error("discard kept the branch")
	}
	closeApp()

	// Restart: the open task comes back paused, with its chat.
	_, d, closeApp = open()
	defer closeApp()
	tasks := d.Tasks()
	if len(tasks) != 1 || tasks[0].Name() != keep.Name() {
		t.Fatalf("restored %v", tasks)
	}
	back := tasks[0]
	drain(back)
	if st := back.(interface{ TaskStatus() string }).TaskStatus(); st != "paused" {
		t.Errorf("restored %s", st)
	}
	if err := back.Send(ctx, "go on"); err == nil {
		t.Error("a restored task went on before resume")
	}
	log, _ := os.ReadFile(filepath.Join(a.tasksDir().Path(keep.Name()), "log.jsonl"))
	if !strings.Contains(string(log), "first job") {
		t.Errorf("chat lost: %s", log)
	}
	if err := d.Resume(ctx, keep.Name()); err != nil {
		t.Fatal(err)
	}
	if err := back.Send(ctx, "go on"); err != nil {
		t.Fatal(err)
	}
	if u := report(d, keep.Name()); u.Report.Commit == "" {
		t.Errorf("resumed turn %+v", u.Report)
	}
}

// US-40 through the app, in a temp repo: approve merges into the checked-out
// branch, uncommitted changes and a detached HEAD are refused, a conflict
// goes back to the task, and a rejection continues the same instance.
func TestApproveTasksThroughTheApp(t *testing.T) {
	ta := newTaskApp(t)
	root := ta.env.Cwd
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	ctx := context.Background()
	_, d, closeApp := ta.open()
	defer closeApp()
	start := func(prompt string) tui.Moon {
		t.Helper()
		m, _, err := d.Delegate(ctx, "dev", prompt, "dev")
		if err != nil {
			t.Fatal(err)
		}
		drainMoon(m)
		if u := ta.report(d, m.Name()); !u.Pending || u.Report.Commit == "" {
			t.Fatalf("not waiting: %+v", u)
		}
		return m
	}
	first, second := start("first"), start("second") // both append to a.txt
	branch := git("symbolic-ref", "--short", "HEAD")
	head := git("rev-parse", "HEAD")

	// Refused: uncommitted changes, then a detached HEAD; nothing moves.
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Approve(ctx, first.Name(), tui.FactsOf(first).Commit, ""); err == nil || !strings.Contains(err.Error(), "dirty_checkout") {
		t.Fatalf("dirty: %v", err)
	}
	git("checkout", "--", "a.txt")
	git("checkout", "-q", "--detach")
	if _, err := d.Approve(ctx, first.Name(), tui.FactsOf(first).Commit, ""); err == nil || !strings.Contains(err.Error(), "check out a branch") {
		t.Fatalf("detached: %v", err)
	}
	git("checkout", "-q", branch)
	if git("rev-parse", "HEAD") != head {
		t.Fatal("a refused merge moved HEAD")
	}

	// Approved: merged --no-ff, worktree and branch gone.
	m, err := d.Approve(ctx, first.Name(), tui.FactsOf(first).Commit, "")
	if err != nil || m.Into != branch || m.Commit != git("rev-parse", "HEAD") {
		t.Fatalf("%+v %v", m, err)
	}
	if git("branch", "--list", "moons/task-"+first.Name()) != "" || git("rev-parse", "HEAD^1") != head {
		t.Error("not a clean --no-ff merge")
	}

	// The user changes the line the second task changed: a conflict,
	// aborted, and the task's next turn.
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("main\nuser\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("commit", "-qam", "user change")
	userHead := git("rev-parse", "HEAD")
	if _, err := d.Approve(ctx, second.Name(), tui.FactsOf(second).Commit, ""); err == nil || !strings.Contains(err.Error(), "merge_conflict") {
		t.Fatalf("conflict: %v", err)
	}
	if git("rev-parse", "HEAD") != userHead || git("status", "--porcelain", "--untracked-files=no") != "" {
		t.Error("the conflict wasn't aborted")
	}
	ta.report(d, second.Name())

	// Rejected: the text is the same instance's next turn.
	if err := d.Reject(ctx, second.Name(), tui.FactsOf(second).Commit, "try again, smaller"); err != nil {
		t.Fatal(err)
	}
	if u := ta.report(d, second.Name()); !u.Pending {
		t.Errorf("after reject: %+v", u)
	}
	log, _ := os.ReadFile(filepath.Join(root, ".moons", "state", "approvals.jsonl"))
	if n := strings.Count(string(log), "\n"); n != 3 || !strings.Contains(string(log), `"answer":"no"`) || !strings.Contains(string(log), "try again, smaller") {
		t.Errorf("log:\n%s", log)
	}
}

// US-41 through the app: --auto-approve merges a task as soon as it
// reports, logs the answer as auto and tells the delegating chat; the
// session says it runs with the flag. Without the flag nothing is answered.
func TestAutoApproveThroughTheApp(t *testing.T) {
	ta := newTaskApp(t)
	ctx := context.Background()
	_, d, s, closeApp := ta.openWith(true)
	defer closeApp()
	if !s.AutoApproving() {
		t.Error("the session doesn't say auto-approve is on")
	}
	m, _, err := d.Delegate(ctx, "dev", "first", "dev")
	if err != nil {
		t.Fatal(err)
	}
	drainMoon(m)
	timeout := time.After(10 * time.Second)
	var note tui.TaskUpdate
	for note.Note == "" {
		select {
		case u := <-d.Updates():
			if u.ID == m.Name() {
				note = u
			}
		case <-timeout:
			t.Fatal("no auto-approve note")
		}
	}
	if !strings.Contains(note.Note, "auto-approved: merge") || !strings.Contains(note.Note, "is merged into") || note.Chat != "dev" {
		t.Fatalf("note %+v", note)
	}
	b, _ := os.ReadFile(filepath.Join(ta.env.Cwd, "a.txt"))
	if !strings.Contains(string(b), "task") {
		t.Errorf("not merged: %q", b)
	}
	log, _ := os.ReadFile(filepath.Join(ta.env.Cwd, ".moons", "state", "approvals.jsonl"))
	if !strings.Contains(string(log), `"by":"auto"`) || !strings.Contains(string(log), `"kind":"merge"`) {
		t.Errorf("log %s", log)
	}
}

func TestAutoApproveFlag(t *testing.T) {
	run := func(args ...string) (int, string) {
		var out, errOut bytes.Buffer
		a := &App{Stdout: &out, Stderr: &errOut, Env: Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Getenv: os.Getenv}}
		return a.Run(args), errOut.String()
	}
	if code, e := run("--auto-approve", "ls"); code != ExitInvalid || !strings.Contains(e, "--auto-approve works with moons and moons serve, not ls") {
		t.Errorf("ls: %d %q", code, e)
	}
	if code, e := run("attach", "--auto-approve"); code != ExitInvalid || !strings.Contains(e, "attach can't turn on --auto-approve") {
		t.Errorf("attach: %d %q", code, e)
	}
	if code, e := run("--auto-approve", "attach"); code != ExitInvalid || !strings.Contains(e, "not attach") {
		t.Errorf("--auto-approve attach: %d %q", code, e)
	}
}

func TestAutoAllowLogsFileChanges(t *testing.T) {
	dir := t.TempDir()
	q := approve.New(dir, nil)
	if autoAllow(q, "t_1") != nil || autoAllow(nil, "") != nil {
		t.Fatal("answers without --auto-approve")
	}
	q.SetAuto(true)
	if !autoAllow(q, "t_1")("Edit: a.txt") {
		t.Fatal("refused")
	}
	log, _ := approve.Log(dir)
	if len(log) != 1 || log[0].Kind != approve.KindFileChange || log[0].By != approve.ByAuto || log[0].TaskID != "t_1" || log[0].Summary != "Edit: a.txt" {
		t.Errorf("%+v", log)
	}
}
