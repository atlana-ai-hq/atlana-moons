package worktree

import (
	"context"
	"path/filepath"
	"strings"
	"sync"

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
// person approving saw reported: anything committed since is refused.
// When that commit was already merged (moons stopped before it recorded the
// merge), the merge it finds is returned and nothing is merged again.
// It refuses a detached HEAD, changes to tracked files and
// untracked files the merge would overwrite; it aborts a merge that
// conflicts (*ConflictError) or that a hook stops. The merge commit follows
// the user's git config: their hooks run and it is signed if they sign.
func (m *Manager) MergeTask(ctx context.Context, id, msg, tip string) (Merged, error) {
	if !taskRe.MatchString(id) {
		return Merged{}, &Error{CodeMergeFailed, i18n.Sprintf("invalid task id %q", id)}
	}
	root, branch := m.Root, TaskBranch(id)
	defer lockRoot(root)()
	into, err := m.git(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || into == "" {
		return Merged{}, &Error{CodeDirtyCheckout, i18n.T("HEAD is detached in the project folder; check out a branch, then /approve again")}
	}
	if tip != "" {
		if c := m.mergedAt(ctx, id, tip); c != "" {
			res := Merged{Into: into, Commit: c, Note: i18n.Sprintf("the task was already merged as %s before moons stopped; recorded, nothing merged again", short(c))}
			switch now, err := m.git(ctx, root, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); {
			case err != nil: // already gone
			case now != tip: // commits nobody approved: keep them
				res.Note = joinNote(res.Note, i18n.Sprintf("the branch %s has commits after the merged one; it was kept", branch))
			default:
				if err := m.DiscardTask(ctx, id); err != nil {
					res.Note = joinNote(res.Note, i18n.Sprintf("merged, but the task's worktree or branch is still there: %v", err))
				}
			}
			return res, nil
		}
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
	// From here on the commit, not the branch name: a branch that moves now
	// can't change what is merged.
	ahead, err := m.git(ctx, root, "rev-list", "--count", "HEAD.."+now)
	if err != nil {
		return Merged{}, wrap(CodeMergeFailed, err)
	}
	res := Merged{Into: into}
	if ahead != "0" {
		if err := m.untrackedInTheWay(ctx, now, into); err != nil {
			return Merged{}, err
		}
		if _, err := m.git(ctx, root, "merge", "--no-ff", "--no-edit", "-m", msg, now); err != nil {
			return Merged{}, m.abortMerge(ctx, into, now, err)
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

// mergeLocks holds one lock per project folder: merges into a checkout run
// one at a time in this process, whichever Manager starts them.
var mergeLocks sync.Map

func lockRoot(root string) (unlock func()) {
	v, _ := mergeLocks.LoadOrStore(filepath.Clean(root), new(sync.Mutex))
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// abortMerge undoes a merge of commit that stopped, and says why. A merge
// in progress of anything else isn't ours (another process started it):
// it is left alone.
func (m *Manager) abortMerge(ctx context.Context, into, commit string, cause error) error {
	if head, err := m.git(ctx, m.Root, "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); err == nil && head != commit {
		return &Error{CodeMergeFailed, i18n.Sprintf("another merge is in progress in the project folder; nothing of this task was merged: %v", cause)}
	}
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

// MergedAt is the merge commit in the checked-out branch that merged task
// id's commit tip, as MergeTask makes it; "" when there is none.
func (m *Manager) MergedAt(ctx context.Context, id, tip string) string {
	if !taskRe.MatchString(id) || tip == "" {
		return ""
	}
	return m.mergedAt(ctx, id, tip)
}

// mergedAt looks only at merges whose second parent is tip and whose
// subject names the task, so a merge of the same commit by someone else, or
// of an unchanged base, doesn't count.
func (m *Manager) mergedAt(ctx context.Context, id, tip string) string {
	out, err := m.git(ctx, m.Root, "rev-list", "--merges", "--parents", "--ancestry-path", tip+"..HEAD")
	if err != nil {
		return ""
	}
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- { // oldest first
		f := strings.Fields(lines[i])
		if len(f) < 3 || f[2] != tip {
			continue
		}
		if s, err := m.git(ctx, m.Root, "log", "-1", "--format=%s", f[0]); err == nil && strings.HasPrefix(s, "Merge task "+id+" ") {
			return f[0]
		}
	}
	return ""
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}
