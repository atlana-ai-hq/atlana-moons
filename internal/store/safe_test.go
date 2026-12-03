//go:build unix

package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// plant makes a file outside the state folder and returns its path.
func plant(t *testing.T) string {
	t.Helper()
	outside := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(outside, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	return outside
}

func assertUnchanged(t *testing.T, outside string) {
	t.Helper()
	b, err := os.ReadFile(outside)
	if err != nil || string(b) != "original" {
		t.Fatalf("outside file changed: %q %v", b, err)
	}
}

func TestAppendRefusesPlantedLogSymlink(t *testing.T) {
	s := New(t.TempDir())
	outside := plant(t)
	dir := filepath.Join(s.Dir, "moons", "m")
	_ = os.MkdirAll(dir, 0o700)
	if err := os.Symlink(outside, filepath.Join(dir, "log.jsonl")); err != nil {
		t.Fatal(err)
	}
	err := s.Append("m", Record{Role: RoleUser, Text: "x"})
	if !errors.Is(err, ErrUnsafeFile) {
		t.Fatalf("Append through symlink: %v", err)
	}
	assertUnchanged(t, outside)
}

func TestAppendChannelRefusesPlantedSymlink(t *testing.T) {
	s := New(t.TempDir())
	outside := plant(t)
	_ = os.MkdirAll(filepath.Join(s.Dir, "channels"), 0o700)
	if err := os.Symlink(outside, filepath.Join(s.Dir, "channels", "c.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendChannel("#c", ChannelRecord{Kind: KindMessage, Text: "x"}); err == nil {
		t.Fatal("AppendChannel through symlink succeeded")
	}
	assertUnchanged(t, outside)
}

func TestAppendRefusesHardLink(t *testing.T) {
	s := New(t.TempDir())
	outside := plant(t)
	dir := filepath.Join(s.Dir, "moons", "m")
	_ = os.MkdirAll(dir, 0o700)
	if err := os.Link(outside, filepath.Join(dir, "log.jsonl")); err != nil {
		t.Skip("hard links not supported:", err)
	}
	if err := s.Append("m", Record{Role: RoleUser, Text: "x"}); !errors.Is(err, ErrUnsafeFile) {
		t.Fatalf("Append through hard link: %v", err)
	}
	assertUnchanged(t, outside)
}

func TestSaveStateIgnoresPlantedTmpSymlink(t *testing.T) {
	s := New(t.TempDir())
	outside := plant(t)
	dir := filepath.Join(s.Dir, "moons", "m")
	_ = os.MkdirAll(dir, 0o700)
	if err := os.Symlink(outside, filepath.Join(dir, "state.json.tmp")); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveState("m", State{SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	assertUnchanged(t, outside)
	if st, err := s.LoadState("m"); err != nil || st.SessionID != "s" {
		t.Fatalf("state %+v %v", st, err)
	}
	fi, err := os.Lstat(filepath.Join(dir, "state.json"))
	if err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("state.json is not a regular file: %v %v", fi, err)
	}
}

func TestSymlinkedComponentOutsideIsRefused(t *testing.T) {
	s := New(t.TempDir())
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "state.json")
	_ = os.WriteFile(outside, []byte("original"), 0o600)
	_ = os.MkdirAll(filepath.Join(s.Dir, "moons"), 0o700)
	if err := os.Symlink(outsideDir, filepath.Join(s.Dir, "moons", "m")); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveState("m", State{SessionID: "s"}); err == nil {
		t.Fatal("SaveState through a symlinked moon folder succeeded")
	}
	if err := s.Append("m", Record{Role: RoleUser, Text: "x"}); err == nil {
		t.Fatal("Append through a symlinked moon folder succeeded")
	}
	if err := s.SaveApprovals("m", map[string]string{"a": "b"}); err == nil {
		t.Fatal("SaveApprovals through a symlinked moon folder succeeded")
	}
	if _, err := s.LoadState("m"); err == nil {
		t.Fatal("LoadState through a symlinked moon folder succeeded")
	}
	assertUnchanged(t, outside)
	entries, _ := os.ReadDir(outsideDir)
	if len(entries) != 1 {
		t.Fatalf("files written outside: %v", entries)
	}
}

func TestStateDirSymlinkIsRefused(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "state")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := New(link).SaveState("m", State{}); !errors.Is(err, ErrUnsafeFile) {
		t.Fatalf("symlinked state folder: %v", err)
	}
}

func TestConcurrentSaveStateAcrossStores(t *testing.T) {
	// Two Stores model two processes: they share no mutex.
	dir := t.TempDir()
	a, b := New(dir), New(dir)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := a
			if i%2 == 1 {
				s = b
			}
			if err := s.SaveState("m", State{SessionID: fmt.Sprintf("s%d", i), RollingSummary: fmt.Sprintf("%0*d", 1000+i*50, i)}); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if _, err := a.LoadState("m"); err != nil {
		t.Fatalf("state corrupted: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "moons", "m"))
	if len(entries) != 1 {
		t.Fatalf("leftover temp files: %v", entries)
	}
}
