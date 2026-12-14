package worktree

// US-50: help with conflicts between parallel tasks: which files a task's
// branch changes, which task's merge last changed a file, and a merge left
// with its conflicts in place for a resolver task.

import (
	"context"
	"os"
	"regexp"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// ChangedFiles lists the files task id's branch changes since it left the
// branch checked out in the project folder (git diff HEAD...branch).
func (m *Manager) ChangedFiles(ctx context.Context, id string) ([]string, error) {
	if !taskRe.MatchString(id) {
		return nil, &Error{CodeMergeFailed, i18n.Sprintf("invalid task id %q", id)}
	}
	out, err := m.git(ctx, m.Root, "diff", "--name-only", "--no-renames", "HEAD..."+TaskBranch(id), "--")
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

// CurrentBranch is the branch checked out in the project folder.
func (m *Manager) CurrentBranch(ctx context.Context) (string, error) {
	return m.git(ctx, m.Root, "symbolic-ref", "--quiet", "--short", "HEAD")
}

// mergeSubject is the subject of a task's merge commit (task.mergeMessage).
var mergeSubject = regexp.MustCompile(`^Merge task (t_[0-9a-f]{12}) `)

// LastTaskMerges tells, for each of files, the task whose merge into the
// checked-out branch last changed it, when that change was a task's merge.
// A file whose last change wasn't one is left out.
func (m *Manager) LastTaskMerges(ctx context.Context, files []string) map[string]string {
	by := map[string]string{}
	for _, f := range files {
		subject, err := m.git(ctx, m.Root, "log", "--first-parent", "-1", "--format=%s", "HEAD", "--", f)
		if err != nil {
			continue
		}
		if sm := mergeSubject.FindStringSubmatch(subject); sm != nil {
			by[f] = sm[1]
		}
	}
	return by
}

// StartMerge merges task from's branch into a's worktree without
// committing, and leaves the conflicts in place (US-50 /resolve): the next
// commit in the worktree is the merge. It returns the conflicting files;
// none when the merge went through cleanly.
func (m *Manager) StartMerge(ctx context.Context, a Assignment, from string) ([]string, error) {
	if !taskRe.MatchString(from) {
		return nil, &Error{CodeMergeFailed, i18n.Sprintf("invalid task id %q", from)}
	}
	_, mergeErr := m.git(ctx, a.Path, "-c", "core.hooksPath="+os.DevNull, "merge", "--no-ff", "--no-commit", TaskBranch(from))
	out, err := m.git(ctx, a.Path, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return nil, wrap(CodeMergeFailed, err)
	}
	if out == "" {
		if mergeErr != nil {
			return nil, &Error{CodeMergeFailed, i18n.Sprintf("git merge failed, nothing was merged: %v", mergeErr)}
		}
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}
