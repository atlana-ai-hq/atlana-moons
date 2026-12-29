// Package taskrun is `moons task-run` (US-33): on a worker host it reads one
// task spec, clones the repository into a temp folder, runs the task with
// the existing supervisor, and pushes the task's own branch after every
// commit. Its output is the task's events (package remote).
//
// Nothing here merges, and nothing but moons/task-<id> is ever pushed. The
// worker host's own provider login and git credentials are used; a remote
// task gets no new approvals, so what would ask the user is refused.
package taskrun

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/remote"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

// Config is what Serve needs from the system.
type Config struct {
	// Run runs a command, as cli.Env's runner; git goes through it.
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)
	// LookPath finds git.
	LookPath func(string) (string, error)
	// TempDir is where the clone goes; "" uses the system's.
	TempDir string
	// Template builds the moon named name from the clone at root.
	Template func(root, name string) (task.Template, error)
	Now      func() time.Time
}

// Serve runs one task: the spec is the first line of in, the events go to
// out. It returns when the task ends, is cancelled, or in closes.
func Serve(ctx context.Context, in io.Reader, out io.Writer, cfg Config) error {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	c := remote.NewConn(in, out)
	fail := func(code string, err error) error {
		_ = c.Send(remote.TypeFailed, remote.Failed{Code: code, Error: err.Error()})
		return err
	}
	e, err := c.Read()
	if err != nil {
		return fail(remote.CodeRefused, err)
	}
	var spec remote.Spec
	if e.Type != remote.TypeTask {
		return fail(remote.CodeRefused, i18n.Errorf("expected a task, got %q", e.Type))
	}
	if err := remote.Decode(e, &spec); err != nil {
		return fail(remote.CodeRefused, err)
	}
	if err := spec.Check(); err != nil {
		return fail(remote.CodeRefused, err)
	}
	dir, err := os.MkdirTemp(cfg.TempDir, "moons-task-")
	if err != nil {
		return fail(remote.CodeRefused, err)
	}
	defer os.RemoveAll(dir)
	root := filepath.Join(dir, "repo")
	git := func(ctx context.Context, args ...string) (string, error) {
		b, err := cfg.Run(ctx, "git", append([]string{"-C", root}, args...)...)
		return strings.TrimSpace(string(b)), err
	}
	if _, err := cfg.Run(ctx, "git", "clone", "--quiet", "--no-checkout", "--", spec.RepoURL, root); err != nil {
		return fail(remote.CodeRefused, i18n.Errorf("can't clone the repository: %v", err))
	}
	start := spec.Base
	if spec.ResumeFrom != "" {
		start = spec.ResumeFrom
	}
	if _, err := git(ctx, "checkout", "--quiet", "--detach", start); err != nil {
		return fail(remote.CodeRefused, i18n.Errorf("commit %s isn't on the remote: %v", start, err))
	}
	tpl, err := cfg.Template(root, spec.Moon)
	if err != nil {
		return fail(remote.CodeRefused, err)
	}
	sup := task.NewSupervisor(task.Config{
		Store: task.Store{Dir: filepath.Join(root, ".moons", "state")},
		Trees: &worktree.Manager{Root: root, LookPath: cfg.LookPath, Run: cfg.Run},
		Now:   cfg.Now,
	})
	defer sup.Stop()
	t, err := task.New(spec.Moon, spec.Prompt, task.User, cfg.Now())
	if err != nil {
		return fail(remote.CodeRefused, err)
	}
	t.ID, t.Branch = spec.ID, spec.Branch
	r, err := sup.StartAs(ctx, tpl, t)
	if err != nil {
		return fail(remote.CodeRefused, err)
	}
	go func() {
		for ev := range r.Events() {
			if ev.Perm != nil { // no one here to ask: refused, and said so
				ev.Perm.Reply(false)
				ev = moon.Event{Kind: moon.EventWarning, Text: i18n.Sprintf("refused %s: a remote task can't ask for permission", ev.Perm.Tool)}
			}
			_ = c.Send(remote.TypeEvent, remote.FromMoon(ev))
		}
	}()
	p := &pusher{c: c, git: git, branch: spec.Branch, pushed: start}
	inputs := make(chan remote.Envelope)
	inErr := make(chan error, 1)
	go func() {
		for {
			e, err := c.Read()
			if err != nil {
				inErr <- err
				return
			}
			inputs <- e
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return p.cancel(sup, r, ctx.Err())
		case err := <-inErr:
			if errors.Is(err, io.EOF) {
				err = errors.New(i18n.T("the connection closed"))
			}
			p.lost = true
			return p.cancel(sup, r, err)
		case e := <-inputs:
			switch e.Type {
			case remote.TypeSend:
				var s remote.Send
				err := remote.Decode(e, &s)
				if err == nil {
					err = r.Send(ctx, s.Text)
				}
				if err != nil {
					_ = c.Send(remote.TypeEvent, remote.Event{Kind: warningKind, Text: err.Error()})
				}
			case remote.TypeCancel:
				return p.cancel(sup, r, nil)
			}
		case u := <-sup.Updates():
			if u.Run != r {
				continue
			}
			if done, err := p.update(u); done {
				return err
			}
		}
	}
}
