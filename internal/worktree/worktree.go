// Package worktree gives each worker moon its own git worktree (US-26), so
// workers on different streams don't share a checkout.
//
// Records live in .moons/state/roles/worktrees/<id>.json and the worktrees in
// .moons/state/worktrees/<id>. The project folder isn't trusted: a cloned
// repository could contain a record. So the folder is derived from the id, and
// git must list it as a worktree of this repository before a moon uses it.
package worktree

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// Error codes.
const (
	CodeGitMissing   = "git_missing"
	CodeCreateFailed = "worktree_create_failed"
	CodeConflict     = "worktree_conflict"
	CodeMissing      = "worktree_missing"
	CodeRemoveFailed = "worktree_remove_failed"
	CodeNotMerged    = "worktree_not_merged"
)

// Error is a failure with a stable code.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Status of an assignment.
const (
	Active  = "active"
	Removed = "removed"
)

// Assignment binds a worker and a stream to a worktree.
type Assignment struct {
	V         int       `json:"v"`
	ID        string    `json:"id"`
	Moon      string    `json:"moon"`
	StreamID  string    `json:"stream_id"`
	Path      string    `json:"path"` // informative: never read back
	Branch    string    `json:"branch"`
	Base      string    `json:"base,omitempty"` // the commit the work starts from (US-27)
	CreatedAt time.Time `json:"created_at"`
	Status    string    `json:"status"`
	// Kind is "task" for a delegated task's worktree (US-38), whose StreamID
	// is the task id; "" for a worker's stream.
	Kind string `json:"kind,omitempty"`
	// Dir is the project folder inside the worktree: Path, or a folder below
	// it when the project isn't at the top of its repository. Active sets it.
	Dir string `json:"-"`
}

// Manager makes and removes the worktrees of the project at Root.
type Manager struct {
	Root     string
	LookPath func(string) (string, error)
	Run      func(ctx context.Context, name string, args ...string) ([]byte, error)
	Now      func() time.Time // nil uses time.Now
	// Guard, when set, runs before each Git command that writes, and its error
	// stops it (US-55: a workspace that lost the repository).
	Guard func(context.Context) error
}

var (
	streamRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,58}[a-z0-9])?$`)
	recordRe = regexp.MustCompile(`^wt_[0-9a-f]{12}\.json$`)
)

const recordDir = "roles/worktrees"

func (m *Manager) state() string { return filepath.Join(m.Root, ".moons", "state") }

func (m *Manager) path(id string) string { return filepath.Join(m.state(), "worktrees", id) }

// Branch is the branch of a stream.
func Branch(stream string) string { return "moons/stream-" + stream }

// Add gives moon a worktree for stream, on the stream's branch: a new one
// from the finished work (see start), or the one an earlier assignment left.
func (m *Manager) Add(ctx context.Context, moon, stream string) (Assignment, error) {
	if !streamRe.MatchString(stream) {
		return Assignment{}, &Error{CodeCreateFailed, i18n.Sprintf("stream id %q must be lowercase letters, digits and dashes", stream)}
	}
	for _, a := range m.List() {
		if a.Moon == moon || a.StreamID == stream {
			return Assignment{}, &Error{CodeConflict, i18n.Sprintf("%s already works on stream %s; release it first with `moons roles release %s`", a.Moon, a.StreamID, a.Moon)}
		}
	}
	prefix, err := m.git(ctx, m.Root, "rev-parse", "--show-prefix")
	if err != nil {
		return Assignment{}, wrap(CodeCreateFailed, err)
	}
	trees, err := m.trees(ctx)
	if err != nil {
		return Assignment{}, wrap(CodeCreateFailed, err)
	}
	branch := Branch(stream)
	for dir, b := range trees {
		if b == branch {
			return Assignment{}, &Error{CodeConflict, i18n.Sprintf("branch %s is already checked out in %s", branch, dir)}
		}
	}
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	now := time.Now
	if m.Now != nil {
		now = m.Now
	}
	a := Assignment{V: 1, ID: "wt_" + hex.EncodeToString(rnd[:]), Moon: moon, StreamID: stream, Branch: branch, CreatedAt: now().UTC(), Status: Active}
	a.Path = m.path(a.ID)
	start, err := m.git(ctx, m.Root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Assignment{}, wrap(CodeCreateFailed, err)
	}
	a.Base = start
	a.Dir = filepath.Join(a.Path, filepath.FromSlash(prefix))
	// Keep the worktrees out of the main checkout's `git status`.
	if err := store.ReplaceFile(m.state(), "worktrees/.gitignore", []byte("*\n")); err != nil {
		return Assignment{}, wrap(CodeCreateFailed, err)
	}
	_, err = m.git(ctx, m.Root, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	isNew := err != nil
	if !isNew { // work that isn't merged yet counts as this stream's
		if base, err := m.git(ctx, m.Root, "merge-base", start, "refs/heads/"+branch); err == nil {
			a.Base = base
		}
	}
	args := []string{"worktree", "add", a.Path, branch}
	if isNew {
		args = []string{"worktree", "add", "-b", branch, a.Path, start}
	}
	if _, err := m.git(ctx, m.Root, args...); err != nil {
		return Assignment{}, wrap(CodeCreateFailed, err)
	}
	if fi, serr := os.Stat(a.Dir); serr != nil || !fi.IsDir() {
		err = &Error{CodeCreateFailed, i18n.Sprintf("the project folder isn't in branch %s; commit it first", branch)}
	} else {
		err = m.save(a)
	}
	if err != nil { // undo: nothing has worked in it yet
		undo := context.WithoutCancel(ctx)
		_, _ = m.git(undo, m.Root, "worktree", "remove", "--force", a.Path)
		if isNew {
			_, _ = m.git(undo, m.Root, "branch", "-D", branch)
		}
		return Assignment{}, wrap(CodeCreateFailed, err)
	}
	return a, nil
}

// Active returns the worktree moon works in now; ok is false when it has
// none. It is an error when the record's worktree isn't there.
func (m *Manager) Active(ctx context.Context, moon string) (a Assignment, ok bool, err error) {
	a, ok = m.find(moon)
	if !ok {
		return a, false, nil
	}
	listed, err := m.listed(ctx, a)
	if err != nil {
		return a, false, wrap(CodeMissing, err)
	}
	fi, serr := os.Lstat(a.Path)
	if !listed || serr != nil || !fi.IsDir() {
		return a, false, &Error{CodeMissing, i18n.Sprintf("the worktree of %s isn't there; release it with `moons roles release %s` and assign it again", moon, moon)}
	}
	prefix, err := m.git(ctx, m.Root, "rev-parse", "--show-prefix")
	if err != nil {
		return a, false, wrap(CodeMissing, err)
	}
	a.Dir = filepath.Join(a.Path, filepath.FromSlash(prefix))
	return a, true, nil
}

// Finish ends moon's assignment once its work is in the main checkout's
// current branch or on the integration branch, where the next worktrees start
// (US-27, US-29). It refuses when the branch has no commits of its own, or
// they aren't merged.
func (m *Manager) Finish(ctx context.Context, moon string) (Assignment, error) {
	a, tip, err := m.ready(ctx, moon)
	if err != nil {
		return a, err
	}
	done := m.integration(ctx)
	if !m.ancestor(ctx, tip, "HEAD") && (done == "" || !m.ancestor(ctx, tip, done)) {
		return a, &Error{CodeNotMerged, i18n.Sprintf("branch %s isn't merged into the project's current branch. If you squashed or rebased it, tick its tasks in the plan and run `moons roles release %s`", a.Branch, moon)}
	}
	return m.Remove(ctx, moon)
}

// Remove ends moon's assignment: it removes the worktree and keeps the
// branch. It refuses when work would be lost.
func (m *Manager) Remove(ctx context.Context, moon string) (Assignment, error) {
	a, ok := m.find(moon)
	if !ok {
		return a, &Error{CodeMissing, i18n.Sprintf("%s has no worktree", moon)}
	}
	return m.remove(ctx, a)
}

// remove takes a's worktree away and keeps its branch, refusing when work
// would be lost.
func (m *Manager) remove(ctx context.Context, a Assignment) (Assignment, error) {
	listed, err := m.listed(ctx, a)
	if err != nil {
		return a, wrap(CodeRemoveFailed, err)
	}
	if _, err := os.Lstat(a.Path); err == nil {
		if !listed {
			return a, &Error{CodeRemoveFailed, i18n.Sprintf("%s isn't a worktree of this repository; check it and remove it yourself", a.Path)}
		}
		out, err := m.git(ctx, a.Path, "status", "--porcelain")
		if err != nil {
			return a, wrap(CodeRemoveFailed, err)
		}
		if out != "" {
			return a, &Error{CodeRemoveFailed, i18n.Sprintf("%s has uncommitted work; commit or discard it first", a.Path)}
		}
		if _, err := m.git(ctx, a.Path, "symbolic-ref", "--quiet", "HEAD"); err != nil {
			return a, &Error{CodeRemoveFailed, i18n.Sprintf("%s isn't on a branch, so its commits could be lost; switch to one first", a.Path)}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return a, wrap(CodeRemoveFailed, err)
	}
	if listed {
		if _, err := m.git(ctx, m.Root, "worktree", "remove", a.Path); err != nil {
			return a, wrap(CodeRemoveFailed, err)
		}
	}
	a.Status = Removed
	if err := m.save(a); err != nil {
		return a, wrap(CodeRemoveFailed, err)
	}
	return a, nil
}

// List returns the active assignments, oldest first. Records that can't be
// read, or whose fields don't fit, are left out.
func (m *Manager) List() []Assignment {
	var out []Assignment
	root, err := os.OpenRoot(m.state()) // links out of the state folder are refused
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
		if a.Status != Active || a.Kind != "" || a.ID+".json" != e.Name() || !streamRe.MatchString(a.StreamID) {
			continue
		}
		a.Path, a.Branch = m.path(a.ID), Branch(a.StreamID)
		out = append(out, a)
	}
	sortAssignments(out)
	return out
}

// sortAssignments orders a oldest first.
func sortAssignments(a []Assignment) {
	slices.SortFunc(a, func(a, b Assignment) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}

func (m *Manager) find(moon string) (Assignment, bool) {
	for _, a := range m.List() {
		if a.Moon == moon {
			return a, true
		}
	}
	return Assignment{}, false
}

func (m *Manager) save(a Assignment) error {
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	return store.ReplaceFile(m.state(), recordDir+"/"+a.ID+".json", append(b, '\n'))
}

// listed reports whether git knows a's folder as a worktree.
func (m *Manager) listed(ctx context.Context, a Assignment) (bool, error) {
	trees, err := m.trees(ctx)
	if err != nil {
		return false, err
	}
	// git prints paths with links followed; the last element may be gone.
	want := a.Path
	if real, err := filepath.EvalSymlinks(filepath.Dir(a.Path)); err == nil {
		want = filepath.Join(real, a.ID)
	}
	_, ok := trees[want]
	return ok, nil
}

// trees maps each worktree of the repository to its branch ("" when detached).
func (m *Manager) trees(ctx context.Context) (map[string]string, error) {
	out, err := m.git(ctx, m.Root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	trees, dir := map[string]string{}, ""
	for _, l := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(l, "worktree "); ok {
			dir = filepath.FromSlash(p)
			trees[dir] = ""
		} else if b, ok := strings.CutPrefix(l, "branch refs/heads/"); ok {
			trees[dir] = b
		}
	}
	return trees, nil
}

func (m *Manager) git(ctx context.Context, dir string, args ...string) (string, error) {
	bin, err := m.LookPath("git")
	if err != nil {
		return "", &Error{CodeGitMissing, i18n.T("git isn't installed or isn't on PATH")}
	}
	if m.Guard != nil && writes(args) {
		if err := m.Guard(ctx); err != nil {
			return "", err
		}
	}
	out, err := m.Run(ctx, bin, append([]string{"-C", dir}, args...)...)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if msg := strings.TrimSpace(string(exit.Stderr)); msg != "" {
			err = fmt.Errorf("%s%w", msg, quiet{exit})
		}
	}
	return strings.TrimRight(string(out), "\r\n"), err
}

// quiet keeps an exit error reachable by errors.As without its text.
type quiet struct{ *exec.ExitError }

func (quiet) Error() string   { return "" }
func (q quiet) Unwrap() error { return q.ExitError }

// wrap gives err a code, unless it has one.
func wrap(code string, err error) error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return &Error{code, err.Error()}
}
