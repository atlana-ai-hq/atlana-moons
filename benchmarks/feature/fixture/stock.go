// Package stock keeps how many of each item are on the shelf, in a JSON file.
package stock

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// Errors callers can check for.
var (
	ErrQuantity  = errors.New("the quantity must be 1 or more")
	ErrNotEnough = errors.New("not enough on the shelf")
)

// Store is a stock file. It is safe for concurrent use.
type Store struct {
	mu    sync.Mutex
	path  string
	items map[string]int
}

// file is the stock file's content.
type file struct {
	Items map[string]int `json:"items"`
}

// Open reads the stock file at path; a file that doesn't exist is empty.
func Open(path string) (*Store, error) {
	s := &Store{path: path, items: map[string]int{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	for name, n := range f.Items {
		s.items[name] = n
	}
	return s, nil
}

// Add puts qty of an item on the shelf.
func (s *Store) Add(item string, qty int) error {
	if qty < 1 {
		return ErrQuantity
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.set(item, s.items[item]+qty)
}

// Remove takes qty of an item off the shelf.
func (s *Store) Remove(item string, qty int) error {
	if qty < 1 {
		return ErrQuantity
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items[item] < qty {
		return ErrNotEnough
	}
	return s.set(item, s.items[item]-qty)
}

// Count is how many of an item are on the shelf.
func (s *Store) Count(item string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.items[item]
}

// Items lists the items on the shelf, sorted.
func (s *Store) Items() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for name := range s.items {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// set changes one count and saves; a change that can't be saved is undone.
func (s *Store) set(item string, n int) error {
	old, had := s.items[item]
	if n == 0 {
		delete(s.items, item)
	} else {
		s.items[item] = n
	}
	if err := s.save(); err != nil {
		if had {
			s.items[item] = old
		} else {
			delete(s.items, item)
		}
		return err
	}
	return nil
}

// save writes the file whole, through a temporary one.
func (s *Store) save() error {
	b, err := json.MarshalIndent(file{Items: s.items}, "", "  ")
	if err != nil {
		return err
	}
	t, err := os.CreateTemp(filepath.Dir(s.path), ".stock-*")
	if err != nil {
		return err
	}
	defer os.Remove(t.Name())
	if _, err := t.Write(b); err != nil {
		t.Close()
		return err
	}
	if err := t.Close(); err != nil {
		return err
	}
	return os.Rename(t.Name(), s.path)
}
