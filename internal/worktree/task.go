package worktree

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// Task worktrees (US-38): each delegated task gets its own worktree and
// branch moons/task-<id>, from the commit the main checkout is on. A moon
// may have many at once. Their records sit with the streams' but carry
// Kind "task", so List and the stream commands never see them.

// Error codes of task worktrees.
const (
	CodeNotAGitRepo = "not_a_git_repo"
	CodeGitTooOld   = "git_too_old"
)

// KindTask marks a task's assignment.
const KindTask = "task"

// MinGit is the oldest git tasks work with (merge-tree --write-tree, which
// merging a task needs).
const MinGit = "2.38"

var taskRe = regexp.MustCompile(`^t_[0-9a-f]{12}$`)

// TaskBranch is the branch of task id.
func TaskBranch(id string) string { return "moons/task-" + id }

// AddTask gives task id of moon a new worktree on a new branch from HEAD.
func (m *Manager) AddTask(ctx context.Context, moon, id string) (Assignment, error) {
	if !taskRe.MatchString(id) {
		return Assignment{}, &Error{CodeCreateFailed, i18n.Sprintf("invalid task id %q", id)}
	}
	if err := m.CheckGit(ctx); err != nil {
		return Assignment{}, err
	}
	if _, ok := m.findTask(id); ok {
		return Assignment{}, &Error{CodeConflict, i18n.Sprintf("task %s already has a worktree", id)}
	}
	prefix, err := m.git(ctx, m.Root, "rev-parse", "--show-prefix")
	if err != nil {
		return Assignment{}, wrap(CodeCreateFailed, err)
	}
	head, err := m.git(ctx, m.Root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Assignment{}, &Error{CodeCreateFailed, i18n.T("the repository has no commit yet; commit something first")}
	}
	branch := TaskBranch(id)
	if _, err := m.git(ctx, m.Root, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		return Assignment{}, &Error{CodeConflict, i18n.Sprintf("branch %s already exists", branch)}
	}
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	now := time.Now
	if m.Now != nil {
		now = m.Now
	}
	a := Assignment{V: 1, ID: "wt_" + hex.EncodeToString(rnd[:]), Moon: moon, StreamID: id, Branch: branch,
		Base: head, CreatedAt: now().UTC(), Status: Active, Kind: KindTask}
	a.Path = m.path(a.ID)
	a.Dir = filepath.Join(a.Path, filepath.FromSlash(prefix))
	if err := store.ReplaceFile(m.state(), "worktrees/.gitignore", []byte("*\n")); err != nil {
		return Assignment{}, wrap(CodeCreateFailed, err)
	}
	if _, err := m.git(ctx, m.Root, "worktree", "add", "-b", branch, a.Path, head); err != nil {
		return Assignment{}, wrap(CodeCreateFailed, err)
	}
	if fi, serr := os.Stat(a.Dir); serr != nil || !fi.IsDir() {
		err = &Error{CodeCreateFailed, i18n.T("the project folder isn't in the current commit; commit it first")}
	} else {
		err = m.save(a)
	}
	if err != nil { // undo: nothing has worked in it yet
		undo := context.WithoutCancel(ctx)
		_, _ = m.git(undo, m.Root, "worktree", "remove", "--force", a.Path)
		_, _ = m.git(undo, m.Root, "branch", "-D", branch)
		return Assignment{}, wrap(CodeCreateFailed, err)
	}
	return a, nil
}

// TaskTree returns task id's worktree; ok is false when it has none. It is
// an error when the record's worktree isn't there.
func (m *Manager) TaskTree(ctx context.Context, id string) (a Assignment, ok bool, err error) {
	a, ok = m.findTask(id)
	if !ok {
		return a, false, nil
	}
	listed, err := m.listed(ctx, a)
	if err != nil {
		return a, false, wrap(CodeMissing, err)
	}
	fi, serr := os.Lstat(a.Path)
	if !listed || serr != nil || !fi.IsDir() {
		return a, false, &Error{CodeMissing, i18n.Sprintf("the worktree of task %s isn't there", id)}
	}
	prefix, err := m.git(ctx, m.Root, "rev-parse", "--show-prefix")
	if err != nil {
		return a, false, wrap(CodeMissing, err)
	}
	a.Dir = filepath.Join(a.Path, filepath.FromSlash(prefix))
	return a, true, nil
}

// RemoveTask removes task id's worktree and keeps its branch. It refuses
// when the worktree has uncommitted work.
func (m *Manager) RemoveTask(ctx context.Context, id string) (Assignment, error) {
	a, ok := m.findTask(id)
	if !ok {
		return a, &Error{CodeMissing, i18n.Sprintf("task %s has no worktree", id)}
	}
	return m.remove(ctx, a)
}

// CheckGit tells whether tasks can work here: git 2.38 or newer, and Root
// inside a git working tree.
func (m *Manager) CheckGit(ctx context.Context) error {
	out, err := m.git(ctx, m.Root, "version")
	if err != nil {
		var e *Error
		if errors.As(err, &e) {
			return e
		}
		return &Error{CodeGitMissing, err.Error()}
	}
	if !gitAtLeast(out, MinGit) {
		return &Error{CodeGitTooOld, i18n.Sprintf("tasks need git %s or newer (%s); update git", MinGit, strings.TrimSpace(out))}
	}
	if inside, err := m.git(ctx, m.Root, "rev-parse", "--is-inside-work-tree"); err != nil || inside != "true" {
		return &Error{CodeNotAGitRepo, i18n.T("tasks need a git repository: run `git init` and commit your project first")}
	}
	return nil
}

// gitAtLeast reads "git version 2.39.5 (Apple Git-154)" and compares the
// major and minor numbers with want ("2.38").
func gitAtLeast(version, want string) bool {
	f := strings.Fields(version)
	if len(f) < 3 {
		return false
	}
	have, need := strings.Split(f[2], "."), strings.Split(want, ".")
	for i := 0; i < 2; i++ {
		if i >= len(have) {
			return false
		}
		h, err := strconv.Atoi(have[i])
		if err != nil {
			return false
		}
		n, _ := strconv.Atoi(need[i])
		if h != n {
			return h > n
		}
	}
	return true
}

// Tasks returns the active task assignments, oldest first.
func (m *Manager) Tasks() []Assignment {
	var out []Assignment
	root, err := os.OpenRoot(m.state())
	if err != nil {
		return nil
	}
	defer root.Close()
	d, err := root.Open(recordDir)
	if err != nil {
		return nil
	}
	defer d.Close()
	ents, _ := d.ReadDir(-1)
	for _, e := range ents {
		if !e.Type().IsRegular() || !recordRe.MatchString(e.Name()) {
			continue
		}
		b, err := root.ReadFile(recordDir + "/" + e.Name())
		var a Assignment
		if err != nil || json.Unmarshal(b, &a) != nil {
			continue
		}
		if a.Status != Active || a.Kind != KindTask || a.ID+".json" != e.Name() || !taskRe.MatchString(a.StreamID) {
			continue
		}
		a.Path, a.Branch = m.path(a.ID), TaskBranch(a.StreamID)
		out = append(out, a)
	}
	sortAssignments(out)
	return out
}

func (m *Manager) findTask(id string) (Assignment, bool) {
	for _, a := range m.Tasks() {
		if a.StreamID == id {
			return a, true
		}
	}
	return Assignment{}, false
}

// StageTask stages every change in a's worktree, ignored files left out, and
// returns what was added, as a diff with no context lines; "" when nothing
// changed.
func (m *Manager) StageTask(ctx context.Context, a Assignment) (string, error) {
	if _, err := m.git(ctx, a.Path, "add", "-A"); err != nil {
		return "", err
	}
	return m.git(ctx, a.Path, "diff", "--cached", "--no-color", "--no-ext-diff", "--no-textconv", "--unified=0")
}

// UnstageTask undoes StageTask; the files keep their changes.
func (m *Manager) UnstageTask(ctx context.Context, a Assignment) error {
	_, err := m.git(ctx, a.Path, "reset", "-q")
	return err
}

// CommitTask commits what is staged in a's worktree and returns the commit.
// No hook runs: the moon may have written them, and the user never approved
// running them. Signing is off too, so no key prompt pops up on every turn;
// the work is signed when it lands (US-40).
func (m *Manager) CommitTask(ctx context.Context, a Assignment, msg string) (string, error) {
	if _, err := m.git(ctx, a.Path, "-c", "core.hooksPath="+os.DevNull, "-c", "commit.gpgsign=false",
		"commit", "-q", "--no-verify", "-m", msg); err != nil {
		return "", err
	}
	return m.git(ctx, a.Path, "rev-parse", "HEAD")
}

// FilesOf lists the files commit sha changed, in a's worktree. A merge
// commit (a resolver's, US-50) lists what it brings to its first parent.
func (m *Manager) FilesOf(ctx context.Context, a Assignment, sha string) ([]string, error) {
	out, err := m.git(ctx, a.Path, "diff", "--name-only", "--no-renames", sha+"^1", sha, "--")
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

// DiscardTask deletes task id's worktree, uncommitted work included, and
// its branch (US-39 /discard). A task without a worktree only loses its
// branch.
func (m *Manager) DiscardTask(ctx context.Context, id string) error {
	if !taskRe.MatchString(id) {
		return &Error{CodeRemoveFailed, i18n.Sprintf("invalid task id %q", id)}
	}
	if a, ok := m.findTask(id); ok {
		listed, err := m.listed(ctx, a)
		if err != nil {
			return wrap(CodeRemoveFailed, err)
		}
		if listed {
			if _, err := m.git(ctx, m.Root, "worktree", "remove", "--force", a.Path); err != nil {
				return wrap(CodeRemoveFailed, err)
			}
		}
		a.Status = Removed
		if err := m.save(a); err != nil {
			return wrap(CodeRemoveFailed, err)
		}
	}
	branch := "refs/heads/" + TaskBranch(id)
	if _, err := m.git(ctx, m.Root, "show-ref", "--verify", "--quiet", branch); err == nil {
		if _, err := m.git(ctx, m.Root, "branch", "-D", TaskBranch(id)); err != nil {
			return wrap(CodeRemoveFailed, err)
		}
	}
	return nil
}
