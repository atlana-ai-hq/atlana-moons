package store

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
)

// ErrUnsafeFile is returned when a store file is a symlink, not a regular
// file, or has more than one hard link: writing to it could change a file
// outside the state folder.
var ErrUnsafeFile = errors.New("store: refusing to use an unsafe file")

// root opens the state folder as an os.Root, creating it (0700) first. Every
// read and write goes through the root, so a symlink inside the folder that
// points outside it is refused. The folder itself must not be a symlink.
func (s *Store) root() (*os.Root, error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil, err
	}
	fi, err := os.Lstat(s.Dir)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
		return nil, fmt.Errorf("%w: %s is not a real folder", ErrUnsafeFile, s.Dir)
	}
	return os.OpenRoot(s.Dir)
}

// readFile reads rel (slash separated, relative to the state folder).
func (s *Store) readFile(rel string) ([]byte, error) {
	r, err := s.root()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return r.ReadFile(rel)
}

// appendFile appends b to rel with one write call. The file is opened with
// O_NOFOLLOW and must be a regular file with a single link.
func (s *Store) appendFile(rel string, b []byte) error {
	r, err := s.root()
	if err != nil {
		return err
	}
	defer r.Close()
	if err := r.MkdirAll(path.Dir(rel), 0o700); err != nil {
		return err
	}
	if fi, err := r.Lstat(rel); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("%w: %s", ErrUnsafeFile, rel)
	}
	f, err := r.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_APPEND|noFollow, 0o600)
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrUnsafeFile, rel, err)
	}
	if err := checkSingleRegular(f); err != nil {
		f.Close()
		return fmt.Errorf("%w: %s: %v", ErrUnsafeFile, rel, err)
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// replaceFile writes b to a fresh, randomly named temp file next to rel and
// renames it over rel, so concurrent writers never share a temp file and a
// planted temp-name symlink is never followed.
func (s *Store) replaceFile(rel string, b []byte) error {
	r, err := s.root()
	if err != nil {
		return err
	}
	defer r.Close()
	return replaceIn(r, rel, b)
}

func replaceIn(r *os.Root, rel string, b []byte) error {
	if err := r.MkdirAll(path.Dir(rel), 0o700); err != nil {
		return err
	}
	var rnd [8]byte
	var f *os.File
	var tmp string
	for range 10 {
		_, _ = rand.Read(rnd[:])
		tmp = rel + ".tmp-" + hex.EncodeToString(rnd[:])
		var err error
		f, err = r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY|noFollow, 0o600)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	if f == nil {
		return fmt.Errorf("store: could not create a temp file for %s", rel)
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		_ = r.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = r.Remove(tmp)
		return err
	}
	if err := r.Rename(tmp, rel); err != nil {
		_ = r.Remove(tmp)
		return err
	}
	return nil
}

// AppendFile appends b to rel (slash separated) inside the state folder dir
// with the same protections as the store's own logs: the folder must be a
// real folder, rel is resolved through an os.Root, opened with O_NOFOLLOW
// and must be a regular file with a single link.
func AppendFile(dir, rel string, b []byte) error {
	return (&Store{Dir: dir}).appendFile(rel, b)
}

// ReplaceFile atomically replaces rel (slash separated) inside the state
// folder dir with b, through an os.Root: a symlinked folder on the way or a
// planted temp-name link is refused instead of written through.
func ReplaceFile(dir, rel string, b []byte) error {
	return (&Store{Dir: dir}).replaceFile(rel, b)
}

// MkdirAll creates rel (slash separated) and its parents, 0700, inside the
// state folder dir, through an os.Root.
func MkdirAll(dir, rel string) error {
	r, err := (&Store{Dir: dir}).root()
	if err != nil {
		return err
	}
	defer r.Close()
	return r.MkdirAll(rel, 0o700)
}

// OpenRoot opens the state folder dir as an os.Root, creating it (0700) first.
// The folder itself must not be a symlink.
func OpenRoot(dir string) (*os.Root, error) { return (&Store{Dir: dir}).root() }
