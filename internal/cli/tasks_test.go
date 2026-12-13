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

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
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

// US-39 through the app: a task reports to the chat that delegated it, a
// cancel keeps its branch with a wip commit, /discard deletes it, and after
// a restart open tasks come back paused with their chats.
func TestFollowTasksThroughTheApp(t *testing.T) {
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
	open := func() (*App, tui.Delegator, func()) {
		var out bytes.Buffer
		a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{quiet{}}}
		s, ok := a.localSession(slog.New(slog.DiscardHandler))
		if !ok {
			t.Fatal(out.String())
		}
		go func() {
			for r := range s.Approvals().Requests() {
				r.Reply <- true
			}
		}()
		return a, s.Delegator(), func() { s.Close() }
	}
	report := func(d tui.Delegator, id string) tui.TaskUpdate {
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
	drain := func(m tui.Moon) {
		go func() {
			for range m.Events() {
			}
		}()
	}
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
