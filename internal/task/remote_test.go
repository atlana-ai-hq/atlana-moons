package task_test

// US-33: a task on a worker, with ssh faked by pipes. The happy path runs
// the real task-run; the failures use a scripted worker.

import (
	"context"
	"io"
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
	"github.com/atlana-ai-hq/atlana-moons/internal/remote"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/taskrun"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func gitRun(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// project is a checkout whose main is pushed to a bare origin.
type project struct {
	work, bare string
}

func newProject(t *testing.T) project {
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
	bare := filepath.Join(t.TempDir(), "origin.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "main", bare).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	work := t.TempDir()
	run(t, work, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, ".gitignore"), []byte(".moons/state/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, work, "add", ".")
	run(t, work, "commit", "-qm", "first")
	run(t, work, "remote", "add", "origin", bare)
	run(t, work, "push", "-q", "origin", "main")
	return project{work: work, bare: bare}
}

// push makes a commit on top of from with files and pushes it to the
// task's branch on the bare origin, as a worker would.
func (p project) push(t *testing.T, id, from string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command("git", "clone", "-q", p.bare, dir).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	run(t, dir, "fetch", "-q", "origin", "+refs/heads/*:refs/remotes/origin/*")
	run(t, dir, "checkout", "-q", "--detach", from)
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "work")
	run(t, dir, "push", "-q", "origin", "HEAD:refs/heads/"+task.Branch(id))
	return run(t, dir, "rev-parse", "HEAD")
}

// fakeDriver writes one file per turn in the task's folder.
type fakeDriver struct{ file, text string }

func (d *fakeDriver) ID() string       { return "fake" }
func (d *fakeDriver) Provider() string { return "fake" }
func (d *fakeDriver) Check(context.Context) (provider.Status, error) {
	return provider.Status{State: provider.StateConnected}, nil
}

func (d *fakeDriver) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	ch := make(chan provider.Event)
	go func() {
		defer close(ch)
		_ = os.WriteFile(filepath.Join(req.Dir, d.file), []byte(d.text), 0o644)
		for _, e := range []provider.Event{
			{Kind: provider.EventTextDelta, Text: "wrote " + d.file},
			{Kind: provider.EventUsage, Usage: &provider.Usage{In: 7, Out: 3}},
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

func spec(name string) moonspec.Moon {
	return moonspec.Moon{Name: name, Provider: "fake", Access: provider.AccessWrite,
		Context: moonspec.Context{MaxTokens: 100000, CompactAt: 0.8, KeepRecentTurns: 2},
		Goals:   moonspec.Goals{Purpose: "Builds.", Tasks: []string{"Write code"}}}
}

// pipes is a fake ssh connection: the worker's side gets in and out.
func pipes() (*task.Pipe, io.Reader, io.WriteCloser) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	return &task.Pipe{In: inW, Out: outR, Close: func() { inW.Close(); outR.Close() }}, inR, outW
}

// realWorker dials the real task-run, with a fake model.
func realWorker(t *testing.T, d *fakeDriver, dials *[]string) task.Dialer {
	tmp := t.TempDir()
	var wg sync.WaitGroup
	t.Cleanup(wg.Wait) // runs before tmp is removed: task-run cleans up first
	return func(_ context.Context, host string) (*task.Pipe, error) {
		*dials = append(*dials, host)
		p, in, out := pipes()
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer out.Close()
			_ = taskrun.Serve(context.Background(), in, out, taskrun.Config{
				Run: gitRun, LookPath: exec.LookPath, TempDir: tmp,
				Template: func(_, name string) (task.Template, error) {
					return task.Template{Spec: spec(name), Build: func(_ string, cfg moon.Config) (moon.Config, error) {
						cfg.Driver = d
						return cfg, nil
					}}, nil
				},
			})
		}()
		return p, nil
	}
}

// scripted dials a worker that runs script on the spec it gets.
func scripted(script func(spec remote.Spec, c *remote.Conn, in io.Reader)) task.Dialer {
	return func(context.Context, string) (*task.Pipe, error) {
		p, in, out := pipes()
		go func() {
			defer out.Close()
			c := remote.NewConn(in, out)
			e, err := c.Read()
			if err != nil {
				return
			}
			var s remote.Spec
			_ = remote.Decode(e, &s)
			script(s, c, in)
		}()
		return p, nil
	}
}

func supervisor(p project, dial task.Dialer) *task.Supervisor {
	return task.NewSupervisor(task.Config{
		Store: task.Store{Dir: filepath.Join(p.work, ".moons", "state")},
		Trees: &worktree.Manager{Root: p.work, LookPath: exec.LookPath, Run: gitRun},
		Dial:  dial,
	})
}

var worker = moonspec.Worker{Host: "build-box", Repo: "origin"}

// waitFor waits for an update about id that satisfies ok.
func waitFor(t *testing.T, s *task.Supervisor, id string, ok func(task.Update) bool) task.Update {
	t.Helper()
	return waitWithin(t, s, id, 20*time.Second, ok)
}

func waitWithin(t *testing.T, s *task.Supervisor, id string, d time.Duration, ok func(task.Update) bool) task.Update {
	t.Helper()
	timeout := time.After(d)
	for {
		select {
		case u := <-s.Updates():
			if u.Task.ID == id && ok(u) {
				return u
			}
		case <-timeout:
			t.Fatalf("no such update about %s", id)
		}
	}
}

func status(st task.Status) func(task.Update) bool {
	return func(u task.Update) bool { return u.Task.Status == st }
}

// A task on a worker reports, and approving it fetches its branch and
// merges it here.
func TestRemoteTaskReportsAndMerges(t *testing.T) {
	p := newProject(t)
	var dials []string
	s := supervisor(p, realWorker(t, &fakeDriver{file: "b.txt", text: "two\n"}, &dials))
	defer s.Stop()
	r, err := s.StartOn(context.Background(), task.Template{Spec: spec("moon-dev")}, "add b.txt", task.User, worker)
	if err != nil {
		t.Fatal(err)
	}
	u := waitFor(t, s, r.Name(), status(task.Reported))
	if u.Report == nil || u.Report.Commit == "" || len(u.Report.Files) != 1 || u.Report.Files[0] != "b.txt" {
		t.Fatalf("report %+v", u.Report)
	}
	if got := r.Task(); got.Host != "build-box" || got.Pushed != u.Report.Commit {
		t.Errorf("task %+v", got)
	}
	if len(dials) != 1 || dials[0] != "build-box" {
		t.Errorf("dialled %v", dials)
	}
	if _, err := os.Stat(filepath.Join(p.work, "b.txt")); err == nil {
		t.Fatal("b.txt is here before the merge")
	}
	m, err := s.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, "")
	if err != nil {
		t.Fatal(err)
	}
	if m.Commit == "" {
		t.Fatalf("merged %+v", m)
	}
	if b, _ := os.ReadFile(filepath.Join(p.work, "b.txt")); string(b) != "two\n" {
		t.Errorf("b.txt is %q", b)
	}
	if r.TaskStatus() != string(task.Approved) {
		t.Errorf("status %s", r.TaskStatus())
	}
}

// A base the worker can't fetch starts nothing.
func TestRemoteBaseNotPushed(t *testing.T) {
	p := newProject(t)
	if err := os.WriteFile(filepath.Join(p.work, "c.txt"), []byte("local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, p.work, "add", "c.txt")
	run(t, p.work, "commit", "-qm", "local only")
	var dials []string
	s := supervisor(p, realWorker(t, &fakeDriver{file: "b.txt", text: "x\n"}, &dials))
	_, err := s.StartOn(context.Background(), task.Template{Spec: spec("moon-dev")}, "x", task.User, worker)
	if err == nil || !strings.Contains(err.Error(), worktree.CodeBaseNotPushed) {
		t.Fatalf("err %v", err)
	}
	if len(dials) != 0 {
		t.Errorf("dialled %v", dials)
	}
}

// The second secret check: a secret in what the worker pushed blocks the
// merge, and a tip that isn't the one the worker named is refused.
func TestRemoteFetchIsChecked(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		files      map[string]string
		lie        bool
	}{
		{"secret", "watcher", map[string]string{"env.txt": "ANTHROPIC_API_KEY=sk-ant-api03-Zx9Qw8Er7Ty6Ui5Op4As3Df2Gh1Jk0Lz\n"}, false},
		{"mismatch", worktree.CodeFetchMismatch, map[string]string{"b.txt": "two\n"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newProject(t)
			s := supervisor(p, scripted(func(sp remote.Spec, c *remote.Conn, in io.Reader) {
				sha := p.push(t, sp.ID, sp.Base, tc.files)
				said := sha
				if tc.lie {
					said = sp.Base // a tip it never pushed
				}
				_ = c.Send(remote.TypeCommitted, remote.Committed{SHA: said})
				_ = c.Send(remote.TypePushed, remote.Pushed{SHA: said})
				_ = c.Send(remote.TypeReported, remote.Reported{Report: "done", SHA: said})
				_, _ = io.Copy(io.Discard, in)
			}))
			defer s.Stop()
			r, err := s.StartOn(context.Background(), task.Template{Spec: spec("moon-dev")}, "work", task.User, worker)
			if err != nil {
				t.Fatal(err)
			}
			waitFor(t, s, r.Name(), status(task.Reported))
			_, err = s.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("approve: %v", err)
			}
			if r.TaskStatus() != string(task.Reported) {
				t.Errorf("status %s", r.TaskStatus())
			}
			if _, err := os.Stat(filepath.Join(p.work, "b.txt")); err == nil {
				t.Error("merged anyway")
			}
			if _, err := os.Stat(filepath.Join(p.work, "env.txt")); err == nil {
				t.Error("merged anyway")
			}
		})
	}
}

// Approving ends the worker's task-run, so it doesn't stay with its clone
// until moons quits.
func TestRemoteApproveEndsTheWorker(t *testing.T) {
	p := newProject(t)
	ended := make(chan string, 1)
	s := supervisor(p, scripted(func(sp remote.Spec, c *remote.Conn, in io.Reader) {
		sha := p.push(t, sp.ID, sp.Base, map[string]string{"b.txt": "two\n"})
		_ = c.Send(remote.TypeCommitted, remote.Committed{SHA: sha, Files: []string{"b.txt"}})
		_ = c.Send(remote.TypePushed, remote.Pushed{SHA: sha})
		_ = c.Send(remote.TypeReported, remote.Reported{Report: "done", SHA: sha})
		e, err := remote.NewConn(in, io.Discard).Read()
		if err != nil {
			ended <- err.Error()
			return
		}
		ended <- e.Type
		_ = c.Send(remote.TypeFailed, remote.Failed{Code: "cancelled", Error: "the task was cancelled"})
	}))
	defer s.Stop()
	r, err := s.StartOn(context.Background(), task.Template{Spec: spec("moon-dev")}, "add b.txt", task.User, worker)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, r.Name(), status(task.Reported))
	if _, err := s.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-ended:
		if got != remote.TypeCancel {
			t.Errorf("the worker got %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("task-run is still running")
	}
	if r.TaskStatus() != string(task.Approved) {
		t.Errorf("status %s", r.TaskStatus())
	}
}

// A lost connection fails the task and keeps its branch; resume starts
// task-run again from the last pushed commit.
func TestRemoteDisconnectAndResume(t *testing.T) {
	p := newProject(t)
	specs := make(chan remote.Spec, 2)
	var first string
	s := supervisor(p, scripted(func(sp remote.Spec, c *remote.Conn, in io.Reader) {
		specs <- sp
		if sp.ResumeFrom == "" {
			first = p.push(t, sp.ID, sp.Base, map[string]string{"b.txt": "half\n"})
			_ = c.Send(remote.TypeCommitted, remote.Committed{SHA: first, Files: []string{"b.txt"}})
			_ = c.Send(remote.TypePushed, remote.Pushed{SHA: first})
			return // the connection drops
		}
		sha := p.push(t, sp.ID, sp.ResumeFrom, map[string]string{"b.txt": "done\n"})
		_ = c.Send(remote.TypeCommitted, remote.Committed{SHA: sha, Files: []string{"b.txt"}})
		_ = c.Send(remote.TypePushed, remote.Pushed{SHA: sha})
		_ = c.Send(remote.TypeReported, remote.Reported{Report: "finished", SHA: sha})
		_, _ = io.Copy(io.Discard, in)
	}))
	defer s.Stop()
	r, err := s.StartOn(context.Background(), task.Template{Spec: spec("moon-dev")}, "write b", task.User, worker)
	if err != nil {
		t.Fatal(err)
	}
	u := waitFor(t, s, r.Name(), status(task.Failed))
	if u.Report == nil || !strings.Contains(u.Report.Err, remote.CodeConnectionLost) {
		t.Fatalf("report %+v", u.Report)
	}
	if got := run(t, p.bare, "rev-parse", "refs/heads/"+task.Branch(r.Name())); got != first {
		t.Errorf("branch at %s, want %s", got, first)
	}
	<-specs
	if err := s.Resume(r.Name()); err != nil {
		t.Fatal(err)
	}
	if sp := <-specs; sp.ResumeFrom != first || !strings.Contains(sp.Prompt, "write b") {
		t.Errorf("retry spec %+v", sp)
	}
	waitFor(t, s, r.Name(), status(task.Reported))
	if _, err := s.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(p.work, "b.txt")); string(b) != "done\n" {
		t.Errorf("b.txt is %q", b)
	}
}

// Cancel asks the worker to stop; the task is cancelled.
func TestRemoteCancel(t *testing.T) {
	p := newProject(t)
	got := make(chan string, 1)
	s := supervisor(p, scripted(func(sp remote.Spec, c *remote.Conn, in io.Reader) {
		e, err := remote.NewConn(in, io.Discard).Read()
		if err == nil {
			got <- e.Type
			_ = c.Send(remote.TypeFailed, remote.Failed{Code: "cancelled", Error: "the task was cancelled"})
		}
	}))
	defer s.Stop()
	r, err := s.StartOn(context.Background(), task.Template{Spec: spec("moon-dev")}, "work", task.User, worker)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Cancel(context.Background(), r.Name()); err != nil {
		t.Fatal(err)
	}
	if typ := <-got; typ != remote.TypeCancel {
		t.Errorf("worker got %s", typ)
	}
	if r.TaskStatus() != string(task.Cancelled) {
		t.Errorf("status %s", r.TaskStatus())
	}
}
