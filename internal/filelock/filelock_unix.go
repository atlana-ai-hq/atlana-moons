//go:build unix

// Package filelock locks an open file for this process. The system lets go of
// the lock when the file is closed or the process dies.
package filelock

import (
	"errors"
	"os"
	"syscall"
)

// TryAlone takes the lock for this holder only, or fails at once.
func TryAlone(f *os.File) error { return flock(f, syscall.LOCK_EX|syscall.LOCK_NB) }

// TryShared takes the lock together with other shared holders, or fails at once.
func TryShared(f *os.File) error { return flock(f, syscall.LOCK_SH|syscall.LOCK_NB) }

// Shared takes a shared lock, and waits while someone has it alone. It also
// turns the lock f has into a shared one; alone says that f has it alone.
func Shared(f *os.File, alone bool) error { return flock(f, syscall.LOCK_SH) }

// Busy reports whether a Try failed because someone else has the lock.
func Busy(err error) bool { return errors.Is(err, syscall.EWOULDBLOCK) }

func flock(f *os.File, how int) error {
	for {
		if err := syscall.Flock(int(f.Fd()), how); !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
