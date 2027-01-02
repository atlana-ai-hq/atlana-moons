//go:build !unix

// Package filelock locks an open file for this process. The system lets go of
// the lock when the file is closed or the process dies.
package filelock

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// TryAlone takes the lock for this holder only, or fails at once.
func TryAlone(f *os.File) error {
	return lockFile(f, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY)
}

// TryShared takes the lock together with other shared holders, or fails at once.
func TryShared(f *os.File) error { return lockFile(f, windows.LOCKFILE_FAIL_IMMEDIATELY) }

// Shared adds a shared lock, and waits while someone else has it alone. A file
// locked alone has both then, and one unlock ends the exclusive one.
func Shared(f *os.File, alone bool) error {
	if err := lockFile(f, 0); err != nil || !alone {
		return err
	}
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, new(windows.Overlapped))
}

// Busy reports whether a Try failed because someone else has the lock.
func Busy(err error) bool { return errors.Is(err, windows.ERROR_LOCK_VIOLATION) }

func lockFile(f *os.File, flags uint32) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, new(windows.Overlapped))
}
