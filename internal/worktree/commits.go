package worktree

import (
	"context"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// New is what a task's branch gained, whoever committed it: moons, or the
// agent with its own `git commit`.
type New struct {
	Commits []string // oldest first, without those a merge brought in
	Files   []string // what those commits changed
	Diff    string   // what each commit added, with no context lines
}

// NewCommits is what tip has that since and the branch checked out in the
// project folder don't: work merged from there was approved already. The
// diff is commit by commit, not start to end: a line one commit added and a
// later one removed is still in the history that gets merged.
func (m *Manager) NewCommits(ctx context.Context, tip, since string) (New, error) {
	var n New
	out, err := m.git(ctx, m.Root, m.newArgs(tip, since, "rev-list", "--reverse", "--first-parent")...)
	if err != nil {
		return n, wrap(CodeMergeFailed, err)
	}
	n.Commits = strings.Fields(out)
	if len(n.Commits) == 0 {
		return n, nil
	}
	if n.Diff, err = m.addedBy(ctx, tip, since); err != nil {
		return n, err
	}
	n.Files, err = m.NewFiles(ctx, tip, since)
	return n, err
}

// NewFiles are the files those same commits changed. With -z, Git gives each
// name as it is; without it, one with an accent comes quoted, in octal codes.
func (m *Manager) NewFiles(ctx context.Context, tip, since string) ([]string, error) {
	out, err := m.git(ctx, m.Root, m.newArgs(tip, since, "log", "--format=", "--no-show-signature", "--first-parent", "-c", "--name-only", "--no-renames", "-z")...)
	if err != nil {
		return nil, wrap(CodeMergeFailed, err)
	}
	var files []string
	seen := map[string]bool{}
	for _, f := range strings.Split(out, "\x00") {
		if f != "" && !seen[f] {
			seen[f] = true
			files = append(files, f)
		}
	}
	return files, nil
}

// addedBy is the diff of every commit tip has that since and the project's
// branch don't. A merge shows only the lines neither side had (-c).
func (m *Manager) addedBy(ctx context.Context, tip, since string) (string, error) {
	out, err := m.git(ctx, m.Root, m.newArgs(tip, since, "log", "--format=", "--no-show-signature", "-p", "-c",
		"--no-color", "--no-ext-diff", "--no-textconv", "--unified=0")...)
	if err != nil {
		return "", &Error{CodeMergeFailed, i18n.Sprintf("can't read the task's commits: %v", err)}
	}
	return out, nil
}

func (m *Manager) newArgs(tip, since string, args ...string) []string {
	args = append(args, tip, "^HEAD")
	if since != "" {
		args = append(args, "^"+since)
	}
	return append(args, "--")
}
