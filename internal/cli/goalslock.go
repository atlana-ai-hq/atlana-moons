package cli

import (
	"os"

	"github.com/atlana-ai-hq/atlana-moons/internal/filelock"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// goalsLockFile is held, shared, by every moons that runs the project's
// orchestrators, and by nobody once they quit or die: the system lets go of
// it. It is empty and stays in place.
const goalsLockFile = "goals.lock"

// goalsLock is this session's hold on goalsLockFile.
type goalsLock struct{ f *os.File }

// lockGoals takes the lock in dir. alone means no other moons has it, and none
// gets it before share.
func lockGoals(dir string) (l *goalsLock, alone bool, err error) {
	r, err := store.OpenRoot(dir)
	if err != nil {
		return nil, false, err
	}
	defer r.Close()
	f, err := r.OpenFile(goalsLockFile, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, err
	}
	l = &goalsLock{f}
	if filelock.TryAlone(f) == nil {
		return l, true, nil
	}
	if err := filelock.Shared(f, false); err != nil { // waits only while another one starts
		l.close()
		return nil, false, err
	}
	return l, false, nil
}

// share lets other moons start, and keeps the lock until close.
func (l *goalsLock) share() error { return filelock.Shared(l.f, true) }

func (l *goalsLock) close() {
	if l != nil {
		_ = l.f.Close()
	}
}
