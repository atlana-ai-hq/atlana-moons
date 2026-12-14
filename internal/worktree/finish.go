package worktree

import (
	"context"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// Integration is the branch `roles integrate` merged finished streams on
// (US-29). The command is gone (US-51), but a stream already merged there
// can still be finished.
const Integration = "moons/integrate"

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
