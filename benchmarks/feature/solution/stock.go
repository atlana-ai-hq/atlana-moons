// Package stock keeps how many of each item are on the shelf, in a JSON file.
package stock

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Errors callers can check for.
var (
	ErrQuantity  = errors.New("the quantity must be 1 or more")
	ErrNotEnough = errors.New("not enough on the shelf")
	// ErrNoReservation: the ID is unknown, ended or expired.
	ErrNoReservation = errors.New("no such reservation")
)

// Store is a stock file. It is safe for concurrent use.
type Store struct {
	// Now is the time reservations are checked against; Open sets time.Now.
	Now func() time.Time

	mu       sync.Mutex
	path     string
	items    map[string]int
	reserved map[string]reservation
	last     int // the last ID given
}

// reservation is stock set aside until a time.
type reservation struct {
	Item  string    `json:"item"`
	Qty   int       `json:"qty"`
	Until time.Time `json:"until"`
}

// file is the stock file's content.
type file struct {
	Items    map[string]int         `json:"items"`
	Reserved map[string]reservation `json:"reserved,omitempty"`
	Last     int                    `json:"last_reservation,omitempty"`
}

// Open reads the stock file at path; a file that doesn't exist is empty.
func Open(path string) (*Store, error) {
	s := &Store{Now: time.Now, path: path, items: map[string]int{}, reserved: map[string]reservation{}}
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
	for id, r := range f.Reserved {
		s.reserved[id] = r
	}
	s.last = f.Last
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
	if s.available(item) < qty {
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

// Available is how many of an item are on the shelf and not reserved.
func (s *Store) Available(item string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.available(item)
}

func (s *Store) available(item string) int {
	n := s.items[item]
	for _, r := range s.reserved {
		if r.Item == item && s.active(r) {
			n -= r.Qty
		}
	}
	return n
}

func (s *Store) active(r reservation) bool { return s.Now().Before(r.Until) }

// Reserve sets qty of an item aside until a time.
func (s *Store) Reserve(item string, qty int, until time.Time) (string, error) {
	if qty < 1 {
		return "", ErrQuantity
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.available(item) < qty {
		return "", ErrNotEnough
	}
	s.last++
	id := "r" + strconv.Itoa(s.last)
	s.reserved[id] = reservation{Item: item, Qty: qty, Until: until}
	if err := s.save(); err != nil {
		delete(s.reserved, id)
		return "", err // the ID stays used: it is never given again
	}
	return id, nil
}

// Release ends a reservation.
func (s *Store) Release(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.end(id)
	if err != nil {
		return err
	}
	if err := s.save(); err != nil {
		s.reserved[id] = r
		return err
	}
	return nil
}

// Take ends a reservation and takes its quantity off the shelf.
func (s *Store) Take(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.end(id)
	if err != nil {
		return err
	}
	if err := s.set(r.Item, s.items[r.Item]-r.Qty); err != nil {
		s.reserved[id] = r
		return err
	}
	return nil
}

// end drops an active reservation, in memory only.
func (s *Store) end(id string) (reservation, error) {
	r, ok := s.reserved[id]
	if !ok || !s.active(r) {
		return reservation{}, ErrNoReservation
	}
	delete(s.reserved, id)
	return r, nil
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
	b, err := json.MarshalIndent(file{Items: s.items, Reserved: s.reserved, Last: s.last}, "", "  ")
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
