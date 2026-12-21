// Package evidence keeps the results of operations in the project's state
// folder, so they can be read again later (docs/adr/0003-saved-runs.md).
//
// Every record is sealed with a key from outside the project: a record that
// was edited, or copied from another project, is refused. Records are removed
// by age, number and size.
package evidence

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// How much is kept. The oldest records go first.
const (
	MaxAge   = 14 * 24 * time.Hour
	MaxRuns  = 200
	MaxBytes = 64 << 20
	maxOne   = 8 << 20 // one record
)

// Reasons a record can't be read.
var (
	ErrNotFound = errors.New("evidence: no such record")
	ErrExpired  = errors.New("evidence: the record is too old")
	ErrInvalid  = errors.New("evidence: the record was changed or isn't from this project")
	ErrTooLarge = errors.New("evidence: the record is too large to keep")
)

// Sealer proves that this user's moons wrote a record for this project
// (scripts.UserApprovals).
type Sealer interface {
	Seal(kind string, b []byte) (string, error)
	Sealed(kind string, b []byte, seal string) (bool, error)
}

// Store is the records of one project, in Dir/runs.
type Store struct {
	Dir  string // the project's state folder (.moons/state)
	Seal Sealer
	Now  func() time.Time // nil is time.Now
}

const (
	folder = "runs"
	kind   = "run"
)

var (
	idRE   = regexp.MustCompile(`^op_[0-9a-f]{12}$`)
	fileRE = regexp.MustCompile(`^op_[0-9a-f]{12}\.json(\.tmp-[0-9a-f]+)?$`) // and what a crash left
)

// ValidID reports whether id can name a record.
func ValidID(id string) bool { return idRE.MatchString(id) }

// head is a record's first line; the body is the rest of the file.
type head struct {
	V    int       `json:"v"`
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	Seal string    `json:"seal"`
}

// signed is what the seal covers.
func (h head) signed(body []byte) []byte {
	h.Seal = ""
	b, _ := json.Marshal(h) // plain data: it can't fail
	return append(append(b, '\n'), body...)
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Put keeps body as id and removes what is over the limits.
func (s *Store) Put(id string, body []byte) error {
	if !ValidID(id) {
		return ErrNotFound
	}
	h := head{V: 1, ID: id, At: s.now().UTC()}
	seal, err := s.Seal.Seal(kind, h.signed(body))
	if err != nil {
		return err
	}
	h.Seal = seal
	b, _ := json.Marshal(h)
	b = append(append(b, '\n'), body...)
	if len(b) > maxOne {
		return ErrTooLarge
	}
	if err := s.ignore(); err != nil {
		return err
	}
	if err := store.ReplaceFile(s.Dir, folder+"/"+id+".json", b); err != nil {
		return err
	}
	s.prune(id + ".json")
	return nil
}

// ignore keeps the records out of Git whatever the project ignores: they would
// otherwise change the very state they describe, and be committed with a task.
func (s *Store) ignore() error {
	const name, want = folder + "/.gitignore", "*\n"
	r, err := store.OpenRoot(s.Dir)
	if err != nil {
		return err
	}
	defer r.Close()
	if b, err := r.ReadFile(name); err == nil && string(b) == want {
		return nil
	}
	return store.ReplaceFile(s.Dir, name, []byte(want))
}

// Get reads a record and when it was made.
func (s *Store) Get(id string) ([]byte, time.Time, error) {
	var none time.Time
	if !ValidID(id) {
		return nil, none, ErrNotFound
	}
	if _, err := os.Lstat(s.Dir); errors.Is(err, fs.ErrNotExist) {
		return nil, none, ErrNotFound // reading creates nothing
	}
	r, err := store.OpenRoot(s.Dir)
	if err != nil {
		return nil, none, err
	}
	defer r.Close()
	name := folder + "/" + id + ".json"
	fi, err := r.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, none, ErrNotFound
	}
	if err != nil {
		return nil, none, err
	}
	if !fi.Mode().IsRegular() {
		return nil, none, ErrInvalid
	}
	f, err := r.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, none, ErrNotFound
	}
	if err != nil {
		return nil, none, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxOne+1))
	if err != nil {
		return nil, none, err
	}
	first, body, ok := bytes.Cut(b, []byte("\n"))
	var h head
	if !ok || len(b) > maxOne || json.Unmarshal(first, &h) != nil || h.ID != id || h.V != 1 {
		return nil, none, ErrInvalid
	}
	good, err := s.Seal.Sealed(kind, h.signed(body), h.Seal)
	if err != nil {
		return nil, none, err
	}
	if !good {
		return nil, none, ErrInvalid
	}
	if s.now().Sub(h.At) > MaxAge {
		return nil, none, ErrExpired
	}
	return body, h.At, nil
}

// prune removes the oldest records over the limits, and never the one just
// written. What it can't remove waits for the next time.
func (s *Store) prune(keep string) {
	r, err := store.OpenRoot(s.Dir)
	if err != nil {
		return
	}
	defer r.Close()
	d, err := r.Open(folder)
	if err != nil {
		return
	}
	list, _ := d.ReadDir(-1)
	d.Close()
	var files []fs.FileInfo
	for _, e := range list {
		if !fileRE.MatchString(e.Name()) || e.Name() == keep {
			continue
		}
		if fi, err := e.Info(); err == nil && !fi.IsDir() {
			files = append(files, fi)
		}
	}
	slices.SortFunc(files, func(a, b fs.FileInfo) int { // newest first
		return cmp.Or(b.ModTime().Compare(a.ModTime()), cmp.Compare(a.Name(), b.Name()))
	})
	var size int64
	if fi, err := r.Lstat(folder + "/" + keep); err == nil {
		size = fi.Size()
	}
	for i, fi := range files {
		size += fi.Size()
		if i+1 >= MaxRuns || size > MaxBytes || s.now().Sub(fi.ModTime()) > MaxAge {
			_ = r.Remove(folder + "/" + fi.Name())
		}
	}
}
