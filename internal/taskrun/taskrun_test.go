package taskrun

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/remote"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
)

// driver is a fake model: turn changes files in the task's folder and
// returns the reply; block, when set, keeps the turn open until cancelled.
type driver struct {
	turn  func(dir string) string
	block bool
}

func (d *driver) ID() string       { return "fake" }
func (d *driver) Provider() string { return "fake" }
func (d *driver) Check(context.Context) (provider.Status, error) {
	return provider.Status{State: provider.StateConnected}, nil
}

func (d *driver) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	ch := make(chan provider.Event)
	go func() {
		defer close(ch)
		reply := d.turn(req.Dir)
		if d.block {
			<-ctx.Done()
			return
		}
		for _, e := range []provider.Event{{Kind: provider.EventTextDelta, Text: reply}, {Kind: provider.EventDone}} {
			select {
			case ch <- e:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// origin is a bare repository with one commit on main, as the shared
// remote; it returns its path and that commit.
func origin(t *testing.T) (string, string) {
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
	work := t.TempDir()
	git(t, work, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, work, "add", ".")
	git(t, work, "commit", "-qm", "first")
	bare := filepath.Join(t.TempDir(), "origin.git")
	if out, err := exec.Command("git", "clone", "-q", "--bare", work, bare).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return bare, git(t, work, "rev-parse", "HEAD")
}

// session runs Serve on a pipe.
type session struct {
	in     *io.PipeWriter
	events chan remote.Envelope
	done   chan error
}

func serve(t *testing.T, d *driver) *session {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &session{in: inW, events: make(chan remote.Envelope, 256), done: make(chan error, 1)}
	cfg := Config{
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).Output()
		},
		LookPath: exec.LookPath, TempDir: t.TempDir(),
		Template: func(root, name string) (task.Template, error) {
			spec := moonspec.Moon{Name: name, Provider: "fake", Access: provider.AccessWrite,
				Context: moonspec.Context{MaxTokens: 100000, CompactAt: 0.8, KeepRecentTurns: 2},
				Goals:   moonspec.Goals{Purpose: "Builds.", Tasks: []string{"Write code"}}}
			return task.Template{Spec: spec, Build: func(_ string, cfg moon.Config) (moon.Config, error) {
				cfg.Driver = d
				return cfg, nil
			}}, nil
		},
	}
	go func() {
		err := Serve(context.Background(), inR, outW, cfg)
		outW.Close()
		s.done <- err
	}()
	go func() {
		c := remote.NewConn(outR, io.Discard)
		for {
			e, err := c.Read()
			if err != nil {
				close(s.events)
				return
			}
			s.events <- e
		}
	}()
	return s
}

func (s *session) send(t *testing.T, typ string, body any) {
	t.Helper()
	if err := remote.NewConn(nil, s.in).Send(typ, body); err != nil {
		t.Fatal(err)
	}
}

// next skips to the next envelope of typ and decodes it into v.
func (s *session) next(t *testing.T, typ string, v any) {
	t.Helper()
	timeout := time.After(15 * time.Second)
	for {
		select {
		case e, ok := <-s.events:
			if !ok {
				t.Fatalf("no %s: the output ended", typ)
			}
			if e.Type == typ {
				if v != nil {
					if err := json.Unmarshal(e.Body, v); err != nil {
						t.Fatal(err)
					}
				}
				return
			}
			if e.Type == remote.TypeFailed && typ != remote.TypeFailed {
				t.Fatalf("failed before %s: %s", typ, e.Body)
			}
		case <-timeout:
			t.Fatalf("no %s", typ)
		}
	}
}

// end closes the input and returns Serve's error.
func (s *session) end(t *testing.T) error {
	t.Helper()
	s.in.Close()
	select {
	case err := <-s.done:
		return err
	case <-time.After(15 * time.Second):
		t.Fatal("task-run didn't end")
		return nil
	}
}

func newSpec(url, base string) remote.Spec {
	return remote.Spec{ID: "t_0123456789ab", Branch: remote.Branch("t_0123456789ab"), RepoURL: url, Base: base, Moon: "moon-dev", Prompt: "add b.txt"}
}

func writes(name, text string) *driver {
	return &driver{turn: func(dir string) string {
		_ = os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644)
		return "added " + name
	}}
}

// A turn's commit is pushed as moons/task-<id>, and only that branch
// changes on the remote.
func TestTaskRunCommitsAndPushes(t *testing.T) {
	bare, base := origin(t)
	s := serve(t, writes("b.txt", "two\n"))
	s.send(t, remote.TypeTask, newSpec(bare, base))
	var c remote.Committed
	s.next(t, remote.TypeCommitted, &c)
	var p remote.Pushed
	s.next(t, remote.TypePushed, &p)
	var r remote.Reported
	s.next(t, remote.TypeReported, &r)
	if c.SHA == "" || p.SHA != c.SHA || r.SHA != c.SHA || r.Report != "added b.txt" {
		t.Fatalf("committed %+v pushed %+v reported %+v", c, p, r)
	}
	if got := git(t, bare, "rev-parse", "refs/heads/moons/task-t_0123456789ab"); got != c.SHA {
		t.Errorf("remote branch at %s, want %s", got, c.SHA)
	}
	if got := git(t, bare, "rev-parse", "refs/heads/main"); got != base {
		t.Errorf("main moved to %s", got)
	}
	if got := git(t, bare, "show", c.SHA+":b.txt"); got != "two" {
		t.Errorf("b.txt is %q", got)
	}
	if err := s.end(t); err == nil {
		t.Error("a closed connection should end with an error")
	}
}

// task-run refuses to work on, or push, any branch but the task's own.
func TestTaskRunRefusesOtherBranches(t *testing.T) {
	bare, base := origin(t)
	for _, branch := range []string{"main", "moons/task-t_aaaaaaaaaaaa", "refs/heads/moons/task-t_0123456789ab"} {
		s := serve(t, writes("b.txt", "x\n"))
		spec := newSpec(bare, base)
		spec.Branch = branch
		s.send(t, remote.TypeTask, spec)
		var f remote.Failed
		s.next(t, remote.TypeFailed, &f)
		if f.Code != remote.CodeRefused || !strings.Contains(f.Error, "may only push") {
			t.Errorf("%s: %+v", branch, f)
		}
		_ = s.end(t)
	}
	if refs := git(t, bare, "for-each-ref", "--format=%(refname)"); refs != "refs/heads/main" {
		t.Errorf("remote refs changed: %s", refs)
	}
}

// A known secret in the changes pauses the task: nothing is committed or
// pushed.
func TestTaskRunSecretIsNotPushed(t *testing.T) {
	bare, base := origin(t)
	s := serve(t, writes("env.txt", "ANTHROPIC_API_KEY=sk-ant-api03-Zx9Qw8Er7Ty6Ui5Op4As3Df2Gh1Jk0Lz\n"))
	s.send(t, remote.TypeTask, newSpec(bare, base))
	s.next(t, remote.TypePaused, nil)
	_ = s.end(t)
	if refs := git(t, bare, "for-each-ref", "--format=%(refname)"); refs != "refs/heads/main" {
		t.Errorf("something was pushed: %s", refs)
	}
}

// What the agent commits itself is pushed too, after the same check.
func TestTaskRunOwnCommits(t *testing.T) {
	for name, tc := range map[string]struct {
		text   string
		pushed bool
	}{
		"clean":  {"two\n", true},
		"secret": {"ANTHROPIC_API_KEY=sk-ant-api03-Zx9Qw8Er7Ty6Ui5Op4As3Df2Gh1Jk0Lz\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			bare, base := origin(t)
			s := serve(t, &driver{turn: func(dir string) string {
				_ = os.WriteFile(filepath.Join(dir, "b.txt"), []byte(tc.text), 0o644)
				git(t, dir, "add", "b.txt")
				git(t, dir, "commit", "-qm", "own")
				return "committed b.txt"
			}})
			s.send(t, remote.TypeTask, newSpec(bare, base))
			if tc.pushed {
				s.next(t, remote.TypePushed, nil)
			} else {
				s.next(t, remote.TypePaused, nil)
				s.send(t, remote.TypeCancel, nil)
			}
			_ = s.end(t)
			refs := git(t, bare, "for-each-ref", "--format=%(refname)")
			if got := strings.Contains(refs, "moons/task-"); got != tc.pushed {
				t.Errorf("pushed %v: %s", got, refs)
			}
		})
	}
}

// Cancel commits what the task changed as wip and pushes it.
func TestTaskRunCancelPushesWork(t *testing.T) {
	bare, base := origin(t)
	d := writes("c.txt", "wip\n")
	d.block = true
	s := serve(t, d)
	s.send(t, remote.TypeTask, newSpec(bare, base))
	deadline := time.Now().Add(10 * time.Second)
	for {
		// The turn has written c.txt once the moon is thinking.
		var e remote.Event
		s.next(t, remote.TypeEvent, &e)
		if e.Kind == moon.EventState && e.State == moon.Running || time.Now().After(deadline) {
			break
		}
	}
	time.Sleep(200 * time.Millisecond)
	s.send(t, remote.TypeCancel, nil)
	var p remote.Pushed
	s.next(t, remote.TypePushed, &p)
	var f remote.Failed
	s.next(t, remote.TypeFailed, &f)
	if f.Code != "cancelled" {
		t.Errorf("failed %+v", f)
	}
	if got := git(t, bare, "show", p.SHA+":c.txt"); got != "wip" {
		t.Errorf("c.txt is %q", got)
	}
	if err := s.end(t); err != nil {
		t.Errorf("cancel ended with %v", err)
	}
}

// A retry resumes from the last pushed commit and fast-forwards the branch.
func TestTaskRunResumes(t *testing.T) {
	bare, base := origin(t)
	s := serve(t, writes("b.txt", "two\n"))
	s.send(t, remote.TypeTask, newSpec(bare, base))
	var first remote.Pushed
	s.next(t, remote.TypePushed, &first)
	_ = s.end(t)

	s = serve(t, writes("d.txt", "three\n"))
	spec := newSpec(bare, base)
	spec.ResumeFrom = first.SHA
	s.send(t, remote.TypeTask, spec)
	var second remote.Pushed
	s.next(t, remote.TypePushed, &second)
	_ = s.end(t)
	if got := git(t, bare, "rev-parse", second.SHA+"^"); got != first.SHA {
		t.Errorf("second commit's parent is %s, want %s", got, first.SHA)
	}
	if got := git(t, bare, "show", second.SHA+":b.txt"); got != "two" {
		t.Errorf("b.txt lost: %q", got)
	}
}

// Another protocol version is refused, naming the side to upgrade.
func TestTaskRunVersion(t *testing.T) {
	s := serve(t, writes("b.txt", "x\n"))
	if _, err := s.in.Write([]byte(`{"v":8,"type":"task","body":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	var f remote.Failed
	s.next(t, remote.TypeFailed, &f)
	if !strings.Contains(f.Error, "upgrade moons on the other side") {
		t.Errorf("failed %+v", f)
	}
	if err := s.end(t); err == nil || errors.Is(err, io.EOF) {
		t.Errorf("err %v", err)
	}
}

// A follow-up turn that can't start says why, as a warning.
func TestTaskRunSendErrorIsShown(t *testing.T) {
	bare, base := origin(t)
	s := serve(t, writes("b.txt", "two\n"))
	s.send(t, remote.TypeTask, newSpec(bare, base))
	s.next(t, remote.TypeReported, nil)
	if _, err := s.in.Write([]byte(`{"v":9,"type":"send","body":"not an object"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	var e remote.Event
	for e.Kind != moon.EventWarning {
		s.next(t, remote.TypeEvent, &e)
	}
	if !strings.Contains(e.Text, "send") {
		t.Errorf("warning %q", e.Text)
	}
	_ = s.end(t)
}
