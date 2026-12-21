package worktree

import (
	"context"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// US-40: an approved task's branch merges into the branch checked out in
// the project folder. Either the merge completes or nothing changes.

// Merge error codes.
const (
	CodeDirtyCheckout = "dirty_checkout"
	CodeMergeConflict = "merge_conflict"
	CodeMergeFailed   = "merge_failed"
	// CodeBranchMoved: the task's branch isn't at the commit that was reported.
	CodeBranchMoved = "branch_moved"
)

// Merged is what MergeTask did.
type Merged struct {
	Into   string // the branch the task merged into
	Commit string // the merge commit; "" when the task had nothing to merge
	Note   string // the task's worktree or branch couldn't be removed
}

// ConflictError is a merge that conflicted; it was aborted.
type ConflictError struct {
	Into  string
	Files []string
}

func (e *ConflictError) Error() string {
	return CodeMergeConflict + ": " + i18n.Sprintf("task branch conflicts with %s in: %s; nothing was merged", e.Into, strings.Join(e.Files, ", "))
}

// MergeTask merges task id's branch --no-ff into the branch checked out in
// the project folder, with msg, then removes the task's worktree and
// branch. With tip set, the branch must be at that commit, the one the
// person approving saw reported: anything committed since is refused. It refuses a detached HEAD, changes to tracked files and
// untracked files the merge would overwrite; it aborts a merge that
// conflicts (*ConflictError) or that a hook stops. The merge commit follows
// the user's git config: their hooks run and it is signed if they sign.
func (m *Manager) MergeTask(ctx context.Context, id, msg, tip string) (Merged, error) {
	if !taskRe.MatchString(id) {
		return Merged{}, &Error{CodeMergeFailed, i18n.Sprintf("invalid task id %q", id)}
	}
	root, branch := m.Root, TaskBranch(id)
	into, err := m.git(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || into == "" {
		return Merged{}, &Error{CodeDirtyCheckout, i18n.T("HEAD is detached in the project folder; check out a branch, then /approve again")}
	}
	if out, err := m.git(ctx, root, "status", "--porcelain", "--untracked-files=no"); err != nil {
		return Merged{}, wrap(CodeMergeFailed, err)
	} else if out != "" {
		return Merged{}, &Error{CodeDirtyCheckout, i18n.Sprintf("%s has uncommitted changes; commit or stash them, then /approve again", into)}
	}
	now, err := m.git(ctx, root, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	if err != nil {
		return Merged{}, &Error{CodeMergeFailed, i18n.Sprintf("the branch %s is gone", branch)}
	}
	if tip != "" && now != tip {
		return Merged{}, &Error{CodeBranchMoved, i18n.Sprintf("the branch %s moved since the task reported (%s, now %s); nothing was merged. /reject it so the task reports what it has now", branch, short(tip), short(now))}
	}
	ahead, err := m.git(ctx, root, "rev-list", "--count", "HEAD.."+branch)
	if err != nil {
		return Merged{}, wrap(CodeMergeFailed, err)
	}
	res := Merged{Into: into}
	if ahead != "0" {
		if err := m.untrackedInTheWay(ctx, branch, into); err != nil {
			return Merged{}, err
		}
		if _, err := m.git(ctx, root, "merge", "--no-ff", "--no-edit", "-m", msg, branch); err != nil {
			return Merged{}, m.abortMerge(ctx, into, err)
		}
		if res.Commit, err = m.git(ctx, root, "rev-parse", "HEAD"); err != nil {
			return Merged{}, wrap(CodeMergeFailed, err)
		}
	}
	if err := m.DiscardTask(ctx, id); err != nil {
		res.Note = i18n.Sprintf("merged, but the task's worktree or branch is still there: %v", err)
	}
	return res, nil
}

// untrackedInTheWay refuses a merge that would write over untracked (or
// ignored) files: git would stop halfway through otherwise.
func (m *Manager) untrackedInTheWay(ctx context.Context, branch, into string) error {
	changed, err := m.git(ctx, m.Root, "diff", "--name-only", "HEAD..."+branch)
	if err != nil {
		return wrap(CodeMergeFailed, err)
	}
	if changed == "" {
		return nil
	}
	args := append([]string{"ls-files", "--others", "--"}, strings.Split(changed, "\n")...)
	in, err := m.git(ctx, m.Root, args...)
	if err != nil {
		return wrap(CodeMergeFailed, err)
	}
	if in != "" {
		return &Error{CodeDirtyCheckout, i18n.Sprintf("%s has untracked files the merge would overwrite: %s; move them, then /approve again", into, strings.ReplaceAll(in, "\n", ", "))}
	}
	return nil
}

// abortMerge undoes a merge that stopped, and says why.
func (m *Manager) abortMerge(ctx context.Context, into string, cause error) error {
	conflicted, _ := m.git(ctx, m.Root, "diff", "--name-only", "--diff-filter=U")
	if _, err := m.git(ctx, m.Root, "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); err == nil {
		if _, err := m.git(ctx, m.Root, "merge", "--abort"); err != nil {
			return &Error{CodeMergeFailed, i18n.Sprintf("the merge stopped and couldn't be aborted: %v; run git merge --abort", err)}
		}
	}
	if conflicted != "" {
		return &ConflictError{Into: into, Files: strings.Split(conflicted, "\n")}
	}
	return &Error{CodeMergeFailed, i18n.Sprintf("git merge failed, nothing was merged: %v", cause)}
}

// TaskTip is the commit task id's branch is at.
func (m *Manager) TaskTip(ctx context.Context, id string) (string, error) {
	if !taskRe.MatchString(id) {
		return "", &Error{CodeMergeFailed, i18n.Sprintf("invalid task id %q", id)}
	}
	return m.git(ctx, m.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+TaskBranch(id))
}
