//go:build unix

package cli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
)

// obedient is a pretend provider that does what the last message says:
// "write <file> <text>" in the folder it was given, or "wait".
type obedient struct{ quiet }

func (obedient) Stream(ctx context.Context, r provider.Request) (<-chan provider.Event, error) {
	ch := make(chan provider.Event, 4)
	if socket := orchestratorSocket(r); socket != "" {
		go func() {
			defer close(ch)
			lead(socket, r.Messages[len(r.Messages)-1].Text)
			ch <- provider.Event{Kind: provider.EventTextDelta, Text: "led"}
			ch <- provider.Event{Kind: provider.EventDone}
		}()
		return ch, nil
	}
	go func() {
		defer close(ch)
		said, _, _ := strings.Cut(r.Messages[len(r.Messages)-1].Text, "\n")
		f := strings.Fields(said)
		if len(f) == 3 && f[0] == "write" && r.Dir != "" {
			if err := os.WriteFile(filepath.Join(r.Dir, f[1]), []byte(f[2]+"\n"), 0o644); err != nil {
				ch <- provider.Event{Kind: provider.EventError, Err: &provider.Error{Message: err.Error()}}
				return
			}
		}
		if f[0] == "wait" {
			<-ctx.Done()
			ch <- provider.Event{Kind: provider.EventError, Err: &provider.Error{Message: ctx.Err().Error()}}
			return
		}
		ch <- provider.Event{Kind: provider.EventTextDelta, Text: "done: " + strings.Join(f, " ")}
		ch <- provider.Event{Kind: provider.EventUsage, Usage: &provider.Usage{In: 900, Out: 100}}
		ch <- provider.Event{Kind: provider.EventDone}
	}()
	return ch, nil
}

// TestHelperServe is the process that serves one project in the tests below.
func TestHelperServe(*testing.T) {
	dirs := strings.Split(os.Getenv("MOONS_TEST_SERVE"), "|")
	if len(dirs) != 4 {
		return
	}
	args := os.Args
	for args[0] != "--" {
		args = args[1:]
	}
	a := &App{Stdout: os.Stdout, Stderr: os.Stderr, Stdin: os.Stdin, Drivers: []provider.Driver{obedient{}},
		Env: Env{ConfigDir: dirs[0], GlobalDir: dirs[1], DataDir: dirs[2], LogDir: dirs[3], LookPath: exec.LookPath, Run: SystemRunner, Getenv: os.Getenv}}
	os.Exit(a.Run(args[1:]))
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v %s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// twoProjects is a workspace whose projects one and two each have a moon dev,
// and idle has none.
func twoProjects(t *testing.T) (Env, string) {
	t.Helper()
	env := serveEnv(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+k+"_NAME", "t")
		t.Setenv("GIT_"+k+"_EMAIL", "t@example.com")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"moons-workspace.yaml": "apiVersion: moons/v1\nkind: Workspace\nid: w\nprojects:\n  idle:\n    path: idle\n  one:\n    path: one\n  two:\n    path: two\n",
		"idle/a.txt": "idle\n"}
	for _, p := range []string{"one", "two"} {
		files[p+"/a.txt"] = p + "\n"
		files[p+"/.gitignore"] = ".moons/state/\n"
		files[p+"/.moons/moons/dev/moon.yaml"] = moonFile("dev", "sonnet") + "access: write\n"
	}
	put(t, root, files)
	for _, p := range []string{"idle", "one", "two"} {
		gitIn(t, root, "init", "-q", "-b", "main", p)
		gitIn(t, filepath.Join(root, p), "add", ".")
		gitIn(t, filepath.Join(root, p), "commit", "-qm", "start "+p)
	}
	short := env.Getenv
	env.Cwd, env.LookPath, env.Run, env.GlobalDir = root, exec.LookPath, SystemRunner, t.TempDir()
	env.Getenv = func(k string) string {
		if v := short(k); v != "" {
			return v
		}
		return os.Getenv(k)
	}
	return env, root
}

func serveCommand(env Env) func(args ...string) (*exec.Cmd, error) {
	return func(args ...string) (*exec.Cmd, error) {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestHelperServe$", "--"}, args...)...)
		cmd.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+env.Getenv("XDG_RUNTIME_DIR"),
			"MOONS_TEST_SERVE="+strings.Join([]string{env.ConfigDir, env.GlobalDir, env.DataDir, env.LogDir}, "|"))
		return cmd, nil
	}
}

type servedWorkspace struct {
	*served
	cmds []*exec.Cmd
}

// startWorkspace runs `moons workspace serve` until it says want.
func startWorkspace(t *testing.T, env Env, want string) *servedWorkspace {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &servedWorkspace{served: &served{out: &syncBuf{}, errOut: &syncBuf{}, code: make(chan int, 1), stop: cancel}}
	make1 := serveCommand(env)
	s.app = &App{Stdout: s.out, Stderr: s.errOut, Env: env, ServeContext: ctx, ServeCommand: func(args ...string) (*exec.Cmd, error) {
		c, err := make1(args...)
		s.cmds = append(s.cmds, c)
		return c, err
	}}
	finished := make(chan struct{})
	go func() { s.code <- s.app.Run([]string{"workspace", "serve"}); close(finished) }()
	t.Cleanup(func() { cancel(); <-finished })
	waitFor(t, "workspace serve says "+want, func() bool { return strings.Contains(s.out.String(), want) }, func() string { return s.out.String() + s.errOut.String() })
	return s
}

func (s *servedWorkspace) shutdown(t *testing.T) {
	t.Helper()
	s.stop()
	select {
	case code := <-s.code:
		if code != ExitOK || !strings.Contains(s.out.String(), "workspace stopped") {
			t.Fatalf("serve exit %d: %s", code, s.out.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("workspace serve didn't stop")
	}
}

func waitFor(t *testing.T, what string, ok func() bool, state func() string) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited for: %s\n%s", what, state())
		}
	}
}

// ws runs `moons workspace <args>` and wants it to succeed.
func ws(t *testing.T, env Env, args ...string) string {
	t.Helper()
	code, out, errOut := run(env, append([]string{"workspace"}, args...)...)
	if code != ExitOK {
		t.Fatalf("%v: %d %s%s", args, code, out, errOut)
	}
	return out
}

// refused runs it and wants it refused, saying want.
func refused(t *testing.T, env Env, want string, args ...string) {
	t.Helper()
	if code, out, errOut := run(env, append([]string{"workspace"}, args...)...); code == ExitOK || !strings.Contains(errOut, want) {
		t.Errorf("%v: %d %s%s, want %q", args, code, out, errOut, want)
	}
}

var refRe = regexp.MustCompile(`(one|two)/t_[0-9a-f]{12}`)

func delegate(t *testing.T, env Env, moon, prompt string) string {
	t.Helper()
	ref := refRe.FindString(ws(t, env, "delegate", moon, prompt))
	if !strings.HasPrefix(ref, strings.Split(moon, "/")[0]+"/") {
		t.Fatalf("delegated to %s, got %q", moon, ref)
	}
	return ref
}

func statusOf(t *testing.T, env Env, ref string) string {
	t.Helper()
	var list []projectTasks
	if err := json.Unmarshal([]byte(ws(t, env, "tasks", "--all", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		for _, tk := range p.Tasks {
			if p.Project+"/"+tk.ID == ref {
				return string(tk.Status)
			}
		}
	}
	return ""
}

func waitStatus(t *testing.T, env Env, ref, want string) {
	t.Helper()
	waitFor(t, ref+" is "+want, func() bool { return statusOf(t, env, ref) == want }, func() string { return statusOf(t, env, ref) })
}

var approveRe = regexp.MustCompile(`--commit ([0-9a-f]+)`)

// show returns the commit to approve, "" when it can't be.
func show(t *testing.T, env Env, ref string) (commit, text string) {
	t.Helper()
	text = ws(t, env, "tasks", "show", ref)
	if m := approveRe.FindStringSubmatch(text); m != nil {
		commit = m[1]
	}
	return commit, text
}

const bothRun = "2 of 3 projects are running"

// The same moon and the same request in two projects: worktree, commit, merge
// and log stay in each one's own repository.
func TestWorkspaceKeepsProjectsApart(t *testing.T) {
	env, root := twoProjects(t)
	idle := diskState(t, filepath.Join(root, "idle"))
	s := startWorkspace(t, env, bothRun)
	if out := s.out.String(); !strings.Contains(out, "idle: left out: it has no moons") || !strings.Contains(out, "one: serving 1 moons") {
		t.Errorf("serve said: %s", out)
	}
	refs := map[string]string{}
	for _, p := range []string{"one", "two"} {
		refs[p] = delegate(t, env, p+"/dev", "write a.txt from-"+p)
	}
	for p, ref := range refs {
		waitStatus(t, env, ref, "reported")
		id, other := strings.TrimPrefix(ref, p+"/"), map[string]string{"one": "two", "two": "one"}[p]
		if got := gitIn(t, filepath.Join(root, p), "show", "moons/task-"+id+":a.txt"); got != "from-"+p {
			t.Errorf("%s has %q", ref, got)
		}
		if got := gitIn(t, filepath.Join(root, other), "branch", "--list", "moons/task-"+id); got != "" {
			t.Errorf("%s has a branch in %s", ref, other)
		}
		if _, err := os.Stat(filepath.Join(root, other, ".moons/state/tasks", id)); err == nil {
			t.Errorf("%s has state in %s", ref, other)
		}
	}
	before := gitIn(t, filepath.Join(root, "two"), "rev-parse", "main")
	commit, text := show(t, env, refs["one"])
	if commit == "" || !strings.Contains(text, "a.txt  +1 -1") || !strings.Contains(text, "into main") {
		t.Fatalf("show: %s", text)
	}
	if out := ws(t, env, "tasks", "approve", refs["one"], "--commit", commit, "looks", "good"); !strings.Contains(out, "one: ") || !strings.Contains(out, "merged into main") {
		t.Errorf("approve: %s", out)
	}
	if got := gitIn(t, filepath.Join(root, "one"), "show", "main:a.txt"); got != "from-one" {
		t.Errorf("one has %q", got)
	}
	if now := gitIn(t, filepath.Join(root, "two"), "rev-parse", "main"); now != before {
		t.Error("approving in one moved two")
	}
	if st := statusOf(t, env, refs["two"]); st != "reported" {
		t.Errorf("two's task is %s", st)
	}
	// Reject, cancel and discard reach only the named one.
	ws(t, env, "tasks", "reject", refs["two"], "write a.txt again")
	waitFor(t, "the rejected task's second commit", func() bool {
		return gitIn(t, filepath.Join(root, "two"), "show", "moons/task-"+strings.TrimPrefix(refs["two"], "two/")+":a.txt") == "again"
	}, func() string { return ws(t, env, "tasks") })
	waitStatus(t, env, refs["two"], "reported")
	slow := delegate(t, env, "two/dev", "wait")
	ws(t, env, "tasks", "cancel", slow)
	waitStatus(t, env, slow, "cancelled")
	refused(t, env, "cancel it first", "tasks", "discard", refs["two"])
	ws(t, env, "tasks", "cancel", refs["two"])
	ws(t, env, "tasks", "discard", refs["two"])
	waitFor(t, "the discarded task is gone", func() bool { st := statusOf(t, env, refs["two"]); return st == "" || st == "discarded" }, func() string { return ws(t, env, "tasks", "--all") })
	s.shutdown(t)
	sameDisk(t, "idle", idle, diskState(t, filepath.Join(root, "idle")))
}

func TestWorkspaceRefusesNames(t *testing.T) {
	env, root := twoProjects(t)
	startWorkspace(t, env, bothRun)
	ref := delegate(t, env, "one/dev", "write a.txt x")
	waitStatus(t, env, ref, "reported")
	id := strings.TrimPrefix(ref, "one/")
	before := diskState(t, root)
	refused(t, env, "name the project too", "delegate", "dev", "write a.txt y")
	refused(t, env, "name the project too", "delegate", "one/", "write a.txt y")
	refused(t, env, "name the project too", "delegate", "one/two/dev", "write a.txt y")
	refused(t, env, "there is no project three", "delegate", "three/dev", "write a.txt y")
	refused(t, env, "unknown_moon", "delegate", "one/nobody", "write a.txt y")
	refused(t, env, "isn't running", "delegate", "idle/dev", "write a.txt y")
	for _, verb := range []string{"show", "approve", "cancel", "discard", "resume"} {
		refused(t, env, "name the project too", "tasks", verb, id)
		refused(t, env, "", "tasks", verb, "two/"+id) // the other project's
	}
	refused(t, env, "name the project too", "tasks", "reject", id, "no")
	refused(t, env, "", "tasks", "reject", "two/"+id, "no")
	sameDisk(t, "refused", before, diskState(t, root))
}

// What changed since `show` is refused, and the approval still waits.
func TestWorkspaceApprovesWhatWasShown(t *testing.T) {
	env, root := twoProjects(t)
	one := filepath.Join(root, "one")
	startWorkspace(t, env, bothRun)
	ref := delegate(t, env, "one/dev", "write b.txt x")
	waitStatus(t, env, ref, "reported")
	tip := gitIn(t, one, "rev-parse", "moons/task-"+strings.TrimPrefix(ref, "one/"))
	refused(t, env, "--commit", "tasks", "approve", ref)
	refused(t, env, "wasn't shown yet", "tasks", "approve", ref, "--commit", tip)
	commit, _ := show(t, env, ref)
	refused(t, env, "isn't the commit", "tasks", "approve", ref, "--commit", "abcdef1")
	refused(t, env, "isn't a commit", "tasks", "approve", ref, "--commit", commit[:4])

	// The target moved.
	put(t, one, map[string]string{"c.txt": "mine"})
	gitIn(t, one, "add", "c.txt")
	gitIn(t, one, "commit", "-qm", "mine")
	refused(t, env, "you reviewed a merge into", "tasks", "approve", ref, "--commit", commit)
	// Another branch at the same commit.
	commit, _ = show(t, env, ref)
	gitIn(t, one, "switch", "-qc", "other")
	refused(t, env, "you reviewed a merge into", "tasks", "approve", ref, "--commit", commit)
	gitIn(t, one, "switch", "-q", "main")
	// The task has a newer commit.
	commit, _ = show(t, env, ref)
	ws(t, env, "tasks", "reject", ref, "write b.txt newer")
	waitFor(t, "the second commit", func() bool {
		return gitIn(t, one, "rev-parse", "moons/task-"+strings.TrimPrefix(ref, "one/")) != tip && statusOf(t, env, ref) == "reported"
	}, func() string { return ws(t, env, "tasks") })
	refused(t, env, "not the one you saw", "tasks", "approve", ref, "--commit", commit)
	// Uncommitted work in the way: show says it and offers no approval.
	put(t, one, map[string]string{"a.txt": "my own change"})
	if commit, text := show(t, env, ref); commit != "" || !strings.Contains(text, "can't be approved now") {
		t.Errorf("a dirty checkout: %s", text)
	}
	gitIn(t, one, "checkout", "-q", "--", "a.txt")
	commit, _ = show(t, env, ref)
	ws(t, env, "tasks", "approve", ref, "--commit", commit)
	if got := gitIn(t, one, "show", "main:b.txt"); got != "newer" {
		t.Errorf("merged %q", got)
	}
	refused(t, env, "wasn't shown yet", "tasks", "approve", ref, "--commit", commit)
}

// A conflict is aborted and goes back to its own task; after a restart the
// other project's approval still waits, and can be given.
func TestWorkspaceConflictAndRestart(t *testing.T) {
	env, root := twoProjects(t)
	one, two := filepath.Join(root, "one"), filepath.Join(root, "two")
	s := startWorkspace(t, env, bothRun)
	r1, r2 := delegate(t, env, "one/dev", "write a.txt task"), delegate(t, env, "two/dev", "write a.txt task")
	waitStatus(t, env, r1, "reported")
	waitStatus(t, env, r2, "reported")
	put(t, one, map[string]string{"a.txt": "person\n"})
	gitIn(t, one, "commit", "-qam", "person")
	commit, text := show(t, env, r1)
	if !strings.Contains(text, "conflict: a.txt") {
		t.Errorf("show: %s", text)
	}
	head := gitIn(t, one, "rev-parse", "main")
	refused(t, env, "conflict", "tasks", "approve", r1, "--commit", commit)
	if gitIn(t, one, "rev-parse", "main") != head || gitIn(t, one, "status", "--porcelain") != "" {
		t.Error("the conflict left something behind")
	}
	waitStatus(t, env, r1, "reported")
	s.shutdown(t)
	if out := ws(t, env, "tasks"); !strings.Contains(out, "two: stopped") || !strings.Contains(out, r2) {
		t.Errorf("stopped: %s", out)
	}
	refused(t, env, "isn't running", "tasks", "cancel", r2)
	refused(t, env, "isn't running", "tasks", "show", r2)
	startWorkspace(t, env, bothRun)
	commit, text = show(t, env, r2)
	if commit == "" {
		t.Fatalf("after a restart: %s", text)
	}
	ws(t, env, "tasks", "approve", r2, "--commit", commit)
	if got := gitIn(t, two, "show", "main:a.txt"); got != "task" {
		t.Errorf("two has %q", got)
	}
	if gitIn(t, one, "rev-parse", "main") != head {
		t.Error("approving in two moved one")
	}
}

// moons died after the merge and before recording it: approving again records
// it, and merges nothing twice.
func TestWorkspaceRestartAfterAMerge(t *testing.T) {
	env, root := twoProjects(t)
	one := filepath.Join(root, "one")
	s := startWorkspace(t, env, bothRun)
	ref := delegate(t, env, "one/dev", "write a.txt task")
	id := strings.TrimPrefix(ref, "one/")
	waitStatus(t, env, ref, "reported")
	s.shutdown(t)
	gitIn(t, one, "merge", "-q", "--no-ff", "-m", "Merge task "+id+" (dev)", "moons/task-"+id)
	head := gitIn(t, one, "rev-parse", "main")
	startWorkspace(t, env, bothRun)
	if st := statusOf(t, env, ref); st != "approved" { // else the restart left it to the person
		commit, text := show(t, env, ref)
		if commit == "" || !strings.Contains(text, "Already merged") {
			t.Fatalf("show: %s", text)
		}
		ws(t, env, "tasks", "approve", ref, "--commit", commit)
	}
	waitStatus(t, env, ref, "approved")
	if gitIn(t, one, "rev-parse", "main") != head {
		t.Error("it merged twice")
	}
}

func TestWorkspaceAndSessionsExcludeEachOther(t *testing.T) {
	env, root := twoProjects(t)
	oneEnv := env
	oneEnv.Cwd = filepath.Join(root, "one")
	// An app is open in one: only two starts.
	code, out := openApp(oneEnv, func() {
		s := startWorkspace(t, env, "1 of 3 projects are running")
		if !strings.Contains(s.out.String(), "moons is open in this project") {
			t.Errorf("serve said: %s", s.out.String())
		}
		refused(t, env, "isn't running", "delegate", "one/dev", "write a.txt x")
		s.shutdown(t)
	})
	if code != ExitOK {
		t.Fatalf("the app: %d %s", code, out)
	}
	// A plain server in one: seen, and never used as if it were the workspace's.
	plain := startServe(t, oneEnv)
	refused(t, env, "wasn't started by a workspace", "delegate", "one/dev", "write a.txt x")
	s := startWorkspace(t, env, "1 of 3 projects are running")
	s.shutdown(t)
	plain.shutdown(t)

	s = startWorkspace(t, env, bothRun)
	for range 5 { // nobody else gets in, neither a session nor another workspace
		if code, out := openApp(oneEnv, func() { t.Error("the app opened") }); code != ExitError {
			t.Errorf("the app: %d %s", code, out)
		}
	}
	b := &App{Stdout: &syncBuf{}, Stderr: &syncBuf{}, Env: env, ServeCommand: serveCommand(env)}
	if code := b.Run([]string{"workspace", "serve"}); code != ExitError {
		t.Errorf("a second workspace: %d %s", code, b.Stdout)
	}
	// One project crashes: its lock is free, the other goes on.
	_ = s.cmds[0].Process.Kill()
	waitFor(t, "one is reported as stopped", func() bool { return strings.Contains(s.out.String(), "one: it stopped") }, s.out.String)
	opened := false
	if code, out := openApp(oneEnv, func() { opened = true }); code != ExitOK || !opened {
		t.Errorf("after a crash: %d %s", code, out)
	}
	waitStatus(t, env, delegate(t, env, "two/dev", "write a.txt x"), "reported")
	s.shutdown(t)
	twoEnv := env
	twoEnv.Cwd = filepath.Join(root, "two")
	if code, out := openApp(twoEnv, func() {}); code != ExitOK {
		t.Errorf("after stopping: %d %s", code, out)
	}
}

// Several start at once: each project has exactly one owner.
func TestWorkspaceStartRace(t *testing.T) {
	env, _ := twoProjects(t)
	const n = 4
	var all []*syncBuf
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, n)
	for range n {
		out := &syncBuf{}
		all = append(all, out)
		a := &App{Stdout: out, Stderr: out, Env: env, ServeContext: ctx, ServeCommand: serveCommand(env)}
		go func() { a.Run([]string{"workspace", "serve"}); done <- struct{}{} }()
	}
	said := func() string {
		s := ""
		for _, b := range all {
			s += b.String() + "--\n"
		}
		return s
	}
	serving := func(p string) int { return strings.Count(said(), p+": serving") }
	waitFor(t, "every start is settled", func() bool {
		for _, b := range all {
			if !strings.Contains(b.String(), "projects are running") && !strings.Contains(b.String(), "no project is running") {
				return false
			}
		}
		return true
	}, said)
	if serving("one") != 1 || serving("two") != 1 {
		t.Errorf("owners: %s", said())
	}
	cancel()
	for range n {
		<-done
	}
}

// The workspace's own process dies without a word: its servers end too.
func TestWorkspaceServersEndWithTheirParent(t *testing.T) {
	env, root := twoProjects(t)
	cmd, err := serveCommand(env)("serve", "--workspace", root, "--project", "one")
	if err != nil {
		t.Fatal(err)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	a := &App{Env: env}
	a.Env.Cwd = filepath.Join(root, "one")
	waitFor(t, "the server answers", a.serving, func() string { return "" })
	in.Close() // what the system does for a dead process
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("it went on without its workspace")
	}
}

// A project whose lock or repository was exchanged stops; the other goes on.
func TestWorkspaceStopsWritingWhenItLosesTheProject(t *testing.T) {
	for name, lose := range map[string]func(t *testing.T, env Env, one string){
		"the lock": func(t *testing.T, env Env, one string) {
			id, err := (&App{Env: Env{Cwd: one, LookPath: env.LookPath, Getenv: env.Getenv}}).repositoryID(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(env.LogDir, "locks", id+".lock")); err != nil {
				t.Fatal(err)
			}
		},
		"the repository": func(t *testing.T, _ Env, one string) {
			if err := os.Rename(one, one+"-old"); err != nil {
				t.Fatal(err)
			}
			gitIn(t, filepath.Dir(one), "clone", "-q", one+"-old", one)
		},
	} {
		t.Run(name, func(t *testing.T) {
			env, root := twoProjects(t)
			s := startWorkspace(t, env, bothRun)
			lose(t, env, filepath.Join(root, "one"))
			waitFor(t, "one stops", func() bool { return strings.Contains(s.out.String(), "one: it stopped") }, s.out.String)
			refused(t, env, "", "delegate", "one/dev", "write a.txt x")
			waitStatus(t, env, delegate(t, env, "two/dev", "write a.txt x"), "reported")
		})
	}
}

// Another origin is noticed at the next write, before it happens.
func TestWorkspaceNoticesAnotherOrigin(t *testing.T) {
	env, root := twoProjects(t)
	one := filepath.Join(root, "one")
	startWorkspace(t, env, bothRun)
	ref := delegate(t, env, "one/dev", "write a.txt x")
	waitStatus(t, env, ref, "reported")
	commit, _ := show(t, env, ref)
	gitIn(t, one, "remote", "add", "origin", "https://example.com/someone/else")
	head := gitIn(t, one, "rev-parse", "main")
	refused(t, env, "isn't the repository", "tasks", "approve", ref, "--commit", commit)
	refused(t, env, "isn't the repository", "delegate", "one/dev", "write a.txt y")
	if gitIn(t, one, "rev-parse", "main") != head {
		t.Error("it merged")
	}
	gitIn(t, one, "remote", "remove", "origin")
	ws(t, env, "tasks", "approve", ref, "--commit", commit)
}

func TestWorkspaceServeRefuses(t *testing.T) {
	env, _ := twoProjects(t)
	refused(t, env, "--auto-approve", "serve", "--auto-approve")
	if code, _, errOut := run(env, "--auto-approve", "workspace", "serve"); code != ExitInvalid || !strings.Contains(errOut, "--auto-approve") {
		t.Errorf("the global flag: %d %s", code, errOut)
	}
	// A disk that can't have the lock: a workspace doesn't start there.
	put(t, env.LogDir, map[string]string{"locks": ""})
	a := &App{Stdout: &syncBuf{}, Stderr: &syncBuf{}, Env: env, ServeCommand: serveCommand(env)}
	if code := a.Run([]string{"workspace", "serve"}); code != ExitError {
		t.Errorf("without a lock: %d %s", code, a.Stdout)
	}
}

// A script allowed in one project is asked for again in the other, though the
// moon and the script are the same.
func TestWorkspacePermissionsStayInTheirProject(t *testing.T) {
	env, root := twoProjects(t)
	for _, p := range []string{"one", "two"} {
		put(t, filepath.Join(root, p), map[string]string{".moons/moons/dev/moon.yaml": moonFile("dev", "sonnet") + "access: write\nscripts:\n  - {name: made, run: sh -c 'echo script > made.txt'}\n"})
		gitIn(t, filepath.Join(root, p), "commit", "-qam", "a script")
	}
	startWorkspace(t, env, bothRun)
	asks := func(p string) func() bool {
		return func() bool {
			return strings.Contains(ws(t, env, "tasks"), p+": questions waiting for your answer: 1")
		}
	}
	list := func() string { return ws(t, env, "tasks") }
	allow := func(p string) {
		t.Helper()
		a := &App{Env: env}
		a.Env.Cwd = filepath.Join(root, p)
		c, err := a.dialServer()
		if err != nil {
			t.Fatal(err)
		}
		r, err := session.Dial(c, "test", "")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		select {
		case q := <-r.Approvals().Requests():
			q.Reply <- true
		case <-time.After(20 * time.Second):
			t.Fatalf("%s asked nothing", p)
		}
		waitFor(t, p+"'s question is answered", func() bool { return !asks(p)() }, list)
	}
	r1 := delegate(t, env, "one/dev", "write a.txt x")
	waitFor(t, "one asks", asks("one"), list)
	allow("one")
	waitStatus(t, env, r1, "reported")
	r2 := delegate(t, env, "two/dev", "write a.txt x")
	waitFor(t, "two asks too", asks("two"), list)
	allow("two")
	waitStatus(t, env, r2, "reported")
	waitStatus(t, env, delegate(t, env, "one/dev", "write a.txt y"), "reported") // one remembers its own
}
