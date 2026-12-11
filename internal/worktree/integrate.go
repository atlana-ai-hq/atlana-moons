package worktree

import (
	"context"
	"errors"
	"os/exec"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// Integration is the local branch finished streams are merged on (US-29).
// Nothing checks it out and nothing pushes it: the user merges it.
const Integration = "moons/integrate"

// CodeIntegrateFailed means a stream can't go on the integration branch.
const CodeIntegrateFailed = "integrate_failed"

// Merge is a stream merged with the work so far, not on any branch yet.
type Merge struct {
	Assignment Assignment
	Commit     string // the merge
	Start      string // the work so far: Start..Commit is what the stream adds
	tip        string // of the stream's branch
	old        string // of the integration branch, "" when there is none
}

// ready returns moon's assignment and the last commit of its branch. It
// refuses when the worktree is on another branch or has no work of its own.
func (m *Manager) ready(ctx context.Context, moon string) (a Assignment, tip string, err error) {
	a, ok, err := m.Active(ctx, moon)
	if err != nil {
		return a, "", err
	}
	if !ok {
		return a, "", &Error{CodeMissing, i18n.Sprintf("%s has no worktree", moon)}
	}
	if head, err := m.git(ctx, a.Path, "symbolic-ref", "--quiet", "HEAD"); err != nil || head != "refs/heads/"+a.Branch {
		return a, "", &Error{CodeNotMerged, i18n.Sprintf("%s isn't on branch %s, so its work may be elsewhere", a.Path, a.Branch)}
	}
	tip, err = m.git(ctx, m.Root, "rev-parse", "--verify", "refs/heads/"+a.Branch)
	if err != nil {
		return a, "", wrap(CodeNotMerged, err)
	}
	if tip == a.Base {
		return a, "", &Error{CodeNotMerged, i18n.Sprintf("branch %s has no commits yet", a.Branch)}
	}
	return a, tip, nil
}

// integration is the last commit of the integration branch, "" without one.
func (m *Manager) integration(ctx context.Context) string {
	c, err := m.git(ctx, m.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+Integration+"^{commit}")
	if err != nil {
		return ""
	}
	return c
}

func (m *Manager) ancestor(ctx context.Context, a, b string) bool {
	_, err := m.git(ctx, m.Root, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

// start is the commit that holds all the finished work: the main checkout's
// commit and the integration branch, merged when each has work of its own.
func (m *Manager) start(ctx context.Context) (string, error) {
	head, err := m.git(ctx, m.Root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	done := m.integration(ctx)
	switch {
	case done == "" || m.ancestor(ctx, done, head):
		return head, nil
	case m.ancestor(ctx, head, done):
		return done, nil
	}
	return m.merge(ctx, done, head, "Merge the current branch into "+Integration,
		i18n.Sprintf("your current branch and %s change the same lines", Integration))
}

// merge commits b merged into a without touching any folder or branch.
func (m *Manager) merge(ctx context.Context, a, b, msg, conflict string) (string, error) {
	out, err := m.git(ctx, m.Root, "merge-tree", "--write-tree", "--name-only", "--no-messages", a, b)
	tree, files, _ := strings.Cut(out, "\n")
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && files != "" {
			return "", &Error{CodeIntegrateFailed, conflict + ": " + strings.Join(strings.Fields(files), ", ")}
		}
		return "", &Error{CodeIntegrateFailed, i18n.Sprintf("git can't merge (git 2.38 or newer is needed): %v", err)}
	}
	c, err := m.git(ctx, m.Root, "commit-tree", tree, "-p", a, "-p", b, "-m", msg)
	if err != nil {
		return "", wrap(CodeIntegrateFailed, err)
	}
	return c, nil
}

// Merge merges the stream moon works on with the finished work. No branch
// changes until Land.
func (m *Manager) Merge(ctx context.Context, moon string) (Merge, error) {
	a, tip, err := m.ready(ctx, moon)
	mg := Merge{Assignment: a, tip: tip}
	if err != nil {
		return mg, err
	}
	if err := m.clean(ctx, a); err != nil {
		return mg, err
	}
	mg.old = m.integration(ctx)
	if mg.Start, err = m.start(ctx); err != nil {
		return mg, wrap(CodeIntegrateFailed, err)
	}
	if m.ancestor(ctx, tip, mg.Start) {
		return mg, &Error{CodeConflict, i18n.Sprintf("branch %s is already merged; run `moons roles done %s`", a.Branch, moon)}
	}
	mg.Commit, err = m.merge(ctx, mg.Start, tip, "Merge stream "+a.StreamID,
		i18n.Sprintf("branch %s conflicts with the finished work", a.Branch))
	return mg, err
}

func (m *Manager) clean(ctx context.Context, a Assignment) error {
	out, err := m.git(ctx, a.Path, "status", "--porcelain")
	if err != nil {
		return wrap(CodeNotMerged, err)
	}
	if out != "" {
		return &Error{CodeNotMerged, i18n.Sprintf("%s has uncommitted work; commit or discard it first", a.Path)}
	}
	return nil
}

// Diff is what the stream adds to the finished work.
func (m *Manager) Diff(ctx context.Context, mg Merge) (string, error) {
	out, err := m.git(ctx, m.Root, "diff", "--no-color", "--no-ext-diff", "--no-textconv", mg.Start, mg.Commit)
	if err != nil {
		return "", wrap(CodeIntegrateFailed, err)
	}
	return out, nil
}

// Land moves the integration branch to the merge. It refuses when the stream
// or the branch changed since Merge.
func (m *Manager) Land(ctx context.Context, mg Merge) error {
	a, tip, err := m.ready(ctx, mg.Assignment.Moon)
	if err != nil {
		return err
	}
	if err := m.clean(ctx, a); err != nil {
		return err
	}
	if a.ID != mg.Assignment.ID || tip != mg.tip {
		return &Error{CodeIntegrateFailed, i18n.Sprintf("branch %s changed while it was being checked; run the command again", a.Branch)}
	}
	trees, err := m.trees(ctx)
	if err != nil {
		return wrap(CodeIntegrateFailed, err)
	}
	for dir, b := range trees {
		if b == Integration { // moving it would leave that folder out of step
			return &Error{CodeConflict, i18n.Sprintf("branch %s is already checked out in %s", Integration, dir)}
		}
	}
	// With the old commit given, git refuses if the branch has moved.
	if _, err := m.git(ctx, m.Root, "update-ref", "-m", "moons: merge stream "+a.StreamID, "refs/heads/"+Integration, mg.Commit, mg.old); err != nil {
		return wrap(CodeIntegrateFailed, err)
	}
	return nil
}
