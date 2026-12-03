//go:build unix

package cli

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"syscall"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// prepareSocketDir makes dir (0700) and checks it is a real folder owned by
// us with mode 0700, so nobody else can swap or reach the socket in it.
func prepareSocketDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
		return i18n.Errorf("the socket folder %s is not a real folder", dir)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Getuid() {
		return i18n.Errorf("the socket folder %s belongs to another user", dir)
	}
	if fi.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return i18n.Errorf("can't make the socket folder %s private: %v", dir, err)
		}
	}
	return nil
}

// removeStaleSocket removes path only if it is a socket we own; nothing
// there is fine. The caller has checked no server answers on it.
func removeStaleSocket(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if fi.Mode().Type() != fs.ModeSocket || !ok || int(st.Uid) != os.Getuid() {
		return i18n.Errorf("%s is in the way and is not a socket left by moons; remove it yourself", path)
	}
	return os.Remove(path)
}

// listenPrivate listens on a Unix socket with umask 077, so the socket is
// never reachable by others, even for a moment.
func listenPrivate(path string) (net.Listener, error) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	return net.Listen("unix", path)
}

// linkCount is a file's number of hard links.
func linkCount(fi fs.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}
