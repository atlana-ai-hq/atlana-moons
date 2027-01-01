package stock

import (
	"errors"
	"path/filepath"
	"testing"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAddRemoveAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stock.json")
	s := open(t, path)
	if err := s.Add("lamp", 5); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("lamp", 2); err != nil {
		t.Fatal(err)
	}
	if n := open(t, path).Count("lamp"); n != 3 {
		t.Errorf("%d lamps after reopening, want 3", n)
	}
	if err := s.Remove("lamp", 3); err != nil || len(s.Items()) != 0 {
		t.Errorf("%v, items %v", err, s.Items())
	}
}

func TestRefusals(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "stock.json"))
	if err := s.Add("lamp", 0); !errors.Is(err, ErrQuantity) {
		t.Errorf("Add 0: %v", err)
	}
	if err := s.Remove("lamp", 1); !errors.Is(err, ErrNotEnough) {
		t.Errorf("Remove from nothing: %v", err)
	}
}
