// Package installer writes a set of files into a folder and can undo an
// install that was interrupted.
package installer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// Interrupt, when set, runs before each step. An error stops the work right
// there, as a crash would.
var Interrupt func(step string) error

func step(name string) error {
	if Interrupt == nil {
		return nil
	}
	return Interrupt(name)
}

const stateDir = ".install"

type entry struct {
	Path    string `json:"path"`
	Existed bool   `json:"existed"`
}

func journalPath(root string) string { return filepath.Join(root, stateDir, "journal.json") }

func backupPath(root, name string) string { return filepath.Join(root, stateDir, "backup", name) }

func saveJournal(root string, done []entry) error {
	b, err := json.Marshal(done)
	if err != nil {
		return err
	}
	tmp := journalPath(root) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, journalPath(root))
}

// Install writes files (name to content) into root. If it stops half way,
// Recover puts root back as it was.
func Install(root string, files map[string]string) error {
	for n := range files {
		if err := local(n); err != nil {
			return err
		}
	}
	if _, err := os.Stat(journalPath(root)); err == nil {
		return errors.New("an interrupted install must be recovered first")
	}
	if err := os.MkdirAll(filepath.Join(root, stateDir, "backup"), 0o700); err != nil {
		return err
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	var done []entry
	for _, n := range names {
		old, err := os.ReadFile(filepath.Join(root, n))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err == nil {
			if err := os.WriteFile(backupPath(root, n), old, 0o600); err != nil {
				return err
			}
		}
		done = append(done, entry{Path: n, Existed: err == nil})
		if err := saveJournal(root, done); err != nil {
			return err
		}
		if err := step("install " + n); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(root, n), []byte(files[n]), 0o644); err != nil {
			return err
		}
	}
	return os.RemoveAll(filepath.Join(root, stateDir))
}

// Recover undoes an interrupted install. It does nothing when there is none.
func Recover(root string) error {
	b, err := os.ReadFile(journalPath(root))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var done []entry
	if err := json.Unmarshal(b, &done); err != nil {
		return err
	}
	// Every path is checked before anything changes.
	for _, e := range done {
		if err := local(e.Path); err != nil {
			return err
		}
	}
	for _, e := range done {
		if err := step("recover " + e.Path); err != nil {
			return err
		}
		if !e.Existed {
			if err := os.Remove(filepath.Join(root, e.Path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			continue
		}
		old, err := os.ReadFile(backupPath(root, e.Path))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(root, e.Path), old, 0o644); err != nil {
			return err
		}
	}
	// The journal goes last: until then Recover can run again.
	return os.RemoveAll(filepath.Join(root, stateDir))
}

// local refuses a name that is absolute or leaves the install folder.
func local(name string) error {
	if !filepath.IsLocal(name) {
		return fmt.Errorf("%q is not inside the install folder", name)
	}
	return nil
}
