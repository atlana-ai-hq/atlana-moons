package taskrun

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/remote"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
)

const warningKind = moon.EventWarning

// pushTimeout bounds one push.
const pushTimeout = 2 * time.Minute

// pusher turns the task's updates into events and pushes its branch.
type pusher struct {
	c      *remote.Conn
	git    func(ctx context.Context, args ...string) (string, error)
	branch string
	pushed string // the last commit on the remote branch, or the start
	lost   bool   // the other side is gone
}

// update handles one task update; done ends task-run.
func (p *pusher) update(u task.Update) (done bool, err error) {
	if rep := u.Report; rep != nil && rep.Commit != "" {
		// Nothing is pushed that the other side didn't hear of: it resumes the
		// task from the last commit it knows, and that push would be refused.
		if err := p.c.Send(remote.TypeCommitted, remote.Committed{SHA: rep.Commit, Files: rep.Files}); err != nil {
			return true, err
		}
		if err := p.push(); err != nil {
			return true, err
		}
	}
	switch task.Status(u.Task.Status) {
	case task.Reported:
		if u.Report != nil {
			_ = p.c.Send(remote.TypeReported, remote.Reported{Report: u.Task.Report, SHA: p.tip()})
		}
	case task.Paused:
		reason := i18n.T("a secret in the task's changes: nothing was committed or pushed")
		if u.Report != nil && u.Report.Note != "" {
			reason = u.Report.Note
		}
		_ = p.c.Send(remote.TypePaused, remote.Paused{Reason: reason})
	case task.Failed:
		msg := i18n.T("the task failed")
		if u.Report != nil && u.Report.Err != "" {
			msg = u.Report.Err
		}
		err := errors.New(msg)
		_ = p.c.Send(remote.TypeFailed, remote.Failed{Error: msg})
		return true, err
	}
	return false, nil
}

// push sends the task branch to the remote: only that branch, never with
// force.
func (p *pusher) push() error {
	ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
	defer cancel()
	ref := "refs/heads/" + p.branch
	if _, err := p.git(ctx, "push", "--quiet", "origin", ref+":"+ref); err != nil {
		err = i18n.Errorf("can't push %s: %v", p.branch, err)
		_ = p.c.Send(remote.TypeFailed, remote.Failed{Error: err.Error()})
		return err
	}
	p.pushed = p.tip()
	_ = p.c.Send(remote.TypePushed, remote.Pushed{SHA: p.pushed})
	return nil
}

// tip is the task branch's commit.
func (p *pusher) tip() string {
	sha, err := p.git(context.Background(), "rev-parse", "--verify", "refs/heads/"+p.branch)
	if err != nil {
		return ""
	}
	return sha
}

// cancel ends the task: what it changed is committed as wip (unless a
// secret is in it) and pushed, then task-run ends with why. When the other
// side is gone the task only stops: see update.
func (p *pusher) cancel(sup *task.Supervisor, r *task.Run, why error) error {
	ctx, stop := context.WithTimeout(context.Background(), pushTimeout)
	defer stop()
	_ = sup.Cancel(ctx, r.Name())
	// Only a commit the task recorded went through the secret check: the
	// agent may have made others.
	if tip := p.tip(); !p.lost && tip != "" && tip != p.pushed && slices.Contains(r.Task().Commits, tip) {
		_ = p.c.Send(remote.TypeCommitted, remote.Committed{SHA: tip})
		if err := p.push(); err != nil {
			return err
		}
	}
	if why == nil {
		_ = p.c.Send(remote.TypeFailed, remote.Failed{Code: "cancelled", Error: i18n.T("the task was cancelled")})
		return nil
	}
	_ = p.c.Send(remote.TypeFailed, remote.Failed{Code: remote.CodeConnectionLost, Error: why.Error()})
	return why
}
