//go:build unix

package cli

import (
	"errors"
	"os"
	"syscall"
)

func tryLockAlone(f *os.File) error { return flock(f, syscall.LOCK_EX|syscall.LOCK_NB) }

// lockShared also turns the lock f has into a shared one.
func lockShared(f *os.File, _ bool) error { return flock(f, syscall.LOCK_SH) }

func flock(f *os.File, how int) error {
	for {
		if err := syscall.Flock(int(f.Fd()), how); !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
