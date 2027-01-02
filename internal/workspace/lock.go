package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"github.com/atlana-ai-hq/atlana-moons/internal/filelock"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// ErrBusy means that another moons has the repository.
var ErrBusy = i18n.Sentinel("another moons is using this repository")

// ErrLost means that a lock no longer protects the repository: stop writing.
var ErrLost = i18n.Sentinel("the repository's lock was replaced; stop and start again")

var repositoryID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Lock is this process's hold on one repository. Nothing uses it until US-55
// (docs/adr/0013-workspace.md): ordinary sessions will share it, as they can
// run side by side today, and a workspace will need it alone.
type Lock struct {
	f    *os.File
	path string
}

// LockShared joins the ordinary sessions of a repository, unless a workspace
// has it. dir is moons' private state folder.
func LockShared(dir, repository string) (*Lock, error) {
	return lock(dir, repository, filelock.TryShared)
}

// LockAlone takes a repository for a workspace, unless anyone has it.
func LockAlone(dir, repository string) (*Lock, error) {
	return lock(dir, repository, filelock.TryAlone)
}

// lock never waits. The system ends the lock with the process, so there is no
// old lock to take over, and no process is ever stopped for one.
func lock(dir, repository string, try func(*os.File) error) (*Lock, error) {
	if !repositoryID.MatchString(repository) {
		return nil, i18n.Errorf("not a repository ID: %q", repository)
	}
	if dir == "" {
		return nil, i18n.New("there is no state folder for the repository's lock")
	}
	dir = filepath.Join(dir, "locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if fi, err := os.Lstat(dir); err != nil {
		return nil, err
	} else if !fi.IsDir() {
		return nil, i18n.Errorf("%s isn't a folder", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := repository + ".lock"
	if fi, err := root.Lstat(name); err == nil && !fi.Mode().IsRegular() {
		return nil, i18n.Errorf("%s isn't a plain file", filepath.Join(dir, name))
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	f, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o600)
	for range 50 { // macOS can say this when several create the file at once
		if !errors.Is(err, fs.ErrNotExist) {
			break
		}
		f, err = root.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o600)
	}
	if err != nil {
		return nil, err
	}
	l := &Lock{f: f, path: filepath.Join(dir, name)}
	if err := try(f); err != nil {
		l.Close()
		if filelock.Busy(err) {
			return nil, ErrBusy
		}
		return nil, i18n.Errorf("this disk can't lock files: %v", err)
	}
	if err := l.Check(); err != nil { // replaced while it was being opened
		l.Close()
		return nil, err
	}
	return l, nil
}

// Check says whether the lock still protects the repository. Call it right
// before a write: someone may have deleted the file, and then another moons
// could lock a new one.
func (l *Lock) Check() error {
	mine, err := l.f.Stat()
	if err != nil {
		return ErrLost
	}
	now, err := os.Lstat(l.path)
	if err != nil || !os.SameFile(mine, now) {
		return ErrLost
	}
	return nil
}

// Close lets go of the repository. The empty file stays.
func (l *Lock) Close() error { return l.f.Close() }
