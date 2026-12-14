package worktree

// US-33: what the local side of a remote task needs from git. The remote
// machine pushes moons/task-<id> to a shared remote; here it is fetched and
// checked before the usual merge.

import (
	"context"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// Remote task errors.
const (
	CodeBaseNotPushed = "base_not_pushed"
	CodeFetchMismatch = "fetch_mismatch"
)

// Head is the commit checked out in the project folder.
func (m *Manager) Head(ctx context.Context) (string, error) {
	head, err := m.git(ctx, m.Root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", &Error{CodeCreateFailed, i18n.T("the repository has no commit yet; commit something first")}
	}
	return head, nil
}

// RemoteURL is remote's URL, as the project's git has it.
func (m *Manager) RemoteURL(ctx context.Context, remote string) (string, error) {
	url, err := m.git(ctx, m.Root, "remote", "get-url", "--", remote)
	if err != nil || url == "" {
		return "", &Error{CodeCreateFailed, i18n.Sprintf("there is no git remote %s in this project", remote)}
	}
	return url, nil
}

// CheckPushed refuses sha when no branch of remote has it, as far as the
// last fetch knows: another machine couldn't start from it.
func (m *Manager) CheckPushed(ctx context.Context, sha, remote string) error {
	out, err := m.git(ctx, m.Root, "branch", "-r", "--format=%(refname:short)", "--contains", sha)
	if err == nil {
		for _, b := range strings.Split(out, "\n") {
			if strings.HasPrefix(b, remote+"/") {
				return nil
			}
		}
	}
	return &Error{CodeBaseNotPushed, i18n.Sprintf("commit %s isn't on %s yet, so the worker can't start from it; push your branch first (git push %s)", short(sha), remote, remote)}
}

// FetchTask fetches task id's branch from remote, checks its tip is want,
// the last commit the worker said it pushed, and returns the diff of what
// it adds to base. The branch is not created yet: see SetTaskBranch.
func (m *Manager) FetchTask(ctx context.Context, remote, id, base, want string) (diff string, err error) {
	if !taskRe.MatchString(id) {
		return "", &Error{CodeMergeFailed, i18n.Sprintf("invalid task id %q", id)}
	}
	tmp := "refs/moons/fetch/" + id
	defer func() { _, _ = m.git(context.WithoutCancel(ctx), m.Root, "update-ref", "-d", tmp) }()
	if _, err := m.git(ctx, m.Root, "fetch", "--quiet", "--no-tags", "--", remote, "+refs/heads/"+TaskBranch(id)+":"+tmp); err != nil {
		return "", &Error{CodeMergeFailed, i18n.Sprintf("can't fetch %s from %s: %v", TaskBranch(id), remote, err)}
	}
	tip, err := m.git(ctx, m.Root, "rev-parse", "--verify", tmp)
	if err != nil {
		return "", wrap(CodeMergeFailed, err)
	}
	if tip != want {
		return "", &Error{CodeFetchMismatch, i18n.Sprintf("%s on %s is at %s, but the worker last pushed %s; nothing was merged", TaskBranch(id), remote, short(tip), short(want))}
	}
	return m.git(ctx, m.Root, "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--unified=0", base, tip, "--")
}

// SetTaskBranch points task id's local branch at sha, for the merge.
func (m *Manager) SetTaskBranch(ctx context.Context, id, sha string) error {
	if !taskRe.MatchString(id) {
		return &Error{CodeMergeFailed, i18n.Sprintf("invalid task id %q", id)}
	}
	if _, err := m.git(ctx, m.Root, "update-ref", "refs/heads/"+TaskBranch(id), sha); err != nil {
		return wrap(CodeMergeFailed, err)
	}
	return nil
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
