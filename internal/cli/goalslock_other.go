//go:build !unix

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

func tryLockAlone(f *os.File) error {
	return lockFile(f, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY)
}

// lockShared adds a shared lock. A file locked alone has both then, and one
// unlock ends the exclusive one.
func lockShared(f *os.File, alone bool) error {
	if err := lockFile(f, 0); err != nil || !alone {
		return err
	}
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, new(windows.Overlapped))
}

func lockFile(f *os.File, flags uint32) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, new(windows.Overlapped))
}
