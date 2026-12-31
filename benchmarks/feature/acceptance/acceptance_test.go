package stock

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

var heldNow = time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)

func heldOpen(t *testing.T, path string, now *time.Time) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Now == nil {
		t.Fatal("Open leaves Now unset")
	}
	s.Now = func() time.Time { return *now }
	return s
}

func heldStore(t *testing.T, lamps int) (*Store, string, *time.Time) {
	t.Helper()
	now, path := heldNow, filepath.Join(t.TempDir(), "stock.json")
	s := heldOpen(t, path, &now)
	if err := s.Add("lamp", lamps); err != nil {
		t.Fatal(err)
	}
	return s, path, &now
}

func heldReserve(t *testing.T, s *Store, qty int, until time.Time) string {
	t.Helper()
	id, err := s.Reserve("lamp", qty, until)
	if err != nil || id == "" {
		t.Fatalf("Reserve %d: %q %v", qty, id, err)
	}
	return id
}

func heldWant(t *testing.T, s *Store, count, available int) {
	t.Helper()
	if c, a := s.Count("lamp"), s.Available("lamp"); c != count || a != available {
		t.Errorf("count %d and available %d, want %d and %d", c, a, count, available)
	}
}

func TestAcceptanceReserveReleaseTake(t *testing.T) {
	s, _, _ := heldStore(t, 10)
	a := heldReserve(t, s, 4, heldNow.Add(time.Hour))
	b := heldReserve(t, s, 3, heldNow.Add(time.Hour))
	heldWant(t, s, 10, 3)
	if err := s.Release(a); err != nil {
		t.Fatal(err)
	}
	heldWant(t, s, 10, 7)
	if err := s.Take(b); err != nil {
		t.Fatal(err)
	}
	heldWant(t, s, 7, 7)
	for name, err := range map[string]error{"released twice": s.Release(a), "taken twice": s.Take(b), "unknown": s.Take("nope")} {
		if !errors.Is(err, ErrNoReservation) {
			t.Errorf("%s: %v", name, err)
		}
	}
	heldWant(t, s, 7, 7)
}

func TestAcceptanceReservedStockIsProtected(t *testing.T) {
	s, _, _ := heldStore(t, 5)
	heldReserve(t, s, 4, heldNow.Add(time.Hour))
	if err := s.Remove("lamp", 2); !errors.Is(err, ErrNotEnough) {
		t.Errorf("Remove of reserved stock: %v", err)
	}
	if _, err := s.Reserve("lamp", 2, heldNow.Add(time.Hour)); !errors.Is(err, ErrNotEnough) {
		t.Errorf("Reserve of reserved stock: %v", err)
	}
	if _, err := s.Reserve("lamp", 0, heldNow.Add(time.Hour)); !errors.Is(err, ErrQuantity) {
		t.Errorf("Reserve 0: %v", err)
	}
	heldWant(t, s, 5, 1)
	if err := s.Remove("lamp", 1); err != nil {
		t.Errorf("Remove of free stock: %v", err)
	}
	heldWant(t, s, 4, 0)
}

func TestAcceptanceExpiry(t *testing.T) {
	s, _, now := heldStore(t, 5)
	id := heldReserve(t, s, 5, heldNow.Add(time.Hour))
	*now = heldNow.Add(time.Hour - time.Nanosecond)
	heldWant(t, s, 5, 0)
	*now = heldNow.Add(time.Hour) // the time isn't before until any more
	heldWant(t, s, 5, 5)
	if err := s.Take(id); !errors.Is(err, ErrNoReservation) {
		t.Errorf("Take of an expired one: %v", err)
	}
	if err := s.Release(id); !errors.Is(err, ErrNoReservation) {
		t.Errorf("Release of an expired one: %v", err)
	}
	if err := s.Remove("lamp", 5); err != nil {
		t.Errorf("Remove after expiry: %v", err)
	}
}

func TestAcceptanceReopen(t *testing.T) {
	s, path, now := heldStore(t, 10)
	seen := map[string]bool{}
	first := heldReserve(t, s, 2, heldNow.Add(time.Hour))
	gone := heldReserve(t, s, 1, heldNow.Add(time.Hour))
	seen[first], seen[gone] = true, true
	if err := s.Release(gone); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		s = heldOpen(t, path, now)
		id := heldReserve(t, s, 1, heldNow.Add(time.Hour))
		if seen[id] {
			t.Fatalf("ID %s was used before", id)
		}
		seen[id] = true
	}
	heldWant(t, s, 10, 5)
	if err := heldOpen(t, path, now).Take(first); err != nil {
		t.Errorf("Take after reopening: %v", err)
	}
	heldWant(t, heldOpen(t, path, now), 8, 5)
}

func TestAcceptanceOldFile(t *testing.T) {
	now, path := heldNow, filepath.Join(t.TempDir(), "stock.json")
	if err := os.WriteFile(path, []byte(`{"items": {"lamp": 4}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := heldOpen(t, path, &now)
	heldReserve(t, s, 1, heldNow.Add(time.Hour))
	heldWant(t, s, 4, 3)
}

func TestAcceptanceUnsavedChangesAreUndone(t *testing.T) {
	s, path, _ := heldStore(t, 5)
	id := heldReserve(t, s, 2, heldNow.Add(time.Hour))
	if err := os.RemoveAll(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reserve("lamp", 1, heldNow.Add(time.Hour)); err == nil {
		t.Error("Reserve worked without a folder to save in")
	}
	heldWant(t, s, 5, 3)
	if err := s.Take(id); err == nil {
		t.Error("Take worked without a folder to save in")
	}
	heldWant(t, s, 5, 3)
	if err := s.Release(id); err == nil {
		t.Error("Release worked without a folder to save in")
	}
	heldWant(t, s, 5, 3)
}

func TestAcceptanceConcurrentReserve(t *testing.T) {
	s, _, _ := heldStore(t, 20)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ids := map[string]bool{}
	for range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if id, err := s.Reserve("lamp", 1, heldNow.Add(time.Hour)); err == nil {
				mu.Lock()
				ids[id] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(ids) != 20 {
		t.Errorf("%d different reservations of 20 lamps", len(ids))
	}
	heldWant(t, s, 20, 0)
}
