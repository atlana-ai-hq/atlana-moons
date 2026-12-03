//go:build !unix

package cli

import (
	"errors"
	"io/fs"
	"net"
	"os"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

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
	return nil
}

func removeStaleSocket(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 || fi.IsDir() {
		return i18n.Errorf("%s is in the way and is not a socket left by moons; remove it yourself", path)
	}
	return os.Remove(path)
}

func listenPrivate(path string) (net.Listener, error) { return net.Listen("unix", path) }

// linkCount is a file's number of hard links (unknown here: 1).
func linkCount(fs.FileInfo) uint64 { return 1 }
