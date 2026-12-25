package evidence

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

const id1 = "op_000000000001"

func open(t *testing.T, data string) *Store {
	t.Helper()
	root := t.TempDir()
	return &Store{Dir: filepath.Join(root, ".moons", "state"), Seal: &scripts.UserApprovals{DataDir: data, Project: root}}
}

func (s *Store) path(id string) string { return filepath.Join(s.Dir, folder, id+".json") }

func wantErr(t *testing.T, s *Store, id string, want error) {
	t.Helper()
	if b, _, err := s.Get(id); !errors.Is(err, want) || b != nil {
		t.Errorf("got %q, %v; want %v", b, err, want)
	}
}

func TestPutGet(t *testing.T) {
	s := open(t, t.TempDir())
	wantErr(t, s, id1, ErrNotFound)
	if _, err := os.Stat(s.Dir); err == nil {
		t.Error("reading made a folder")
	}
	if err := s.Put(id1, Meta{}, []byte("a\nb\n")); err != nil {
		t.Fatal(err)
	}
	// Another process, after a restart.
	again := &Store{Dir: s.Dir, Seal: s.Seal}
	if b, at, err := again.Get(id1); err != nil || string(b) != "a\nb\n" || time.Since(at) > time.Minute {
		t.Errorf("%q %v %v", b, at, err)
	}
	if fi, err := os.Stat(s.path(id1)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", fi.Mode(), err)
	}
	if b, _ := os.ReadFile(filepath.Join(s.Dir, folder, ".gitignore")); string(b) != "*\n" {
		t.Errorf("git would see the records: %q", b)
	}
	for _, bad := range []string{"", "..", "../x", "op_1", id1 + "/..", "op_00000000000G"} {
		wantErr(t, s, bad, ErrNotFound)
		if s.Put(bad, Meta{}, nil) == nil {
			t.Errorf("wrote %q", bad)
		}
	}
	if err := s.Put("op_000000000002", Meta{}, make([]byte, maxOne)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("%v", err)
	}
}

// A record that someone edited, renamed or brought from elsewhere is refused.
func TestNotOurs(t *testing.T) {
	data := t.TempDir()
	s := open(t, data)
	if err := s.Put(id1, Meta{}, []byte(`{"status":"failed"}`)); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.path(id1))
	if err != nil {
		t.Fatal(err)
	}
	const id2 = "op_000000000002"
	write := func(s *Store, id, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(s.path(id)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.path(id), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().UTC().Format("2006")
	for name, text := range map[string]string{
		"body":      strings.Replace(string(raw), "failed", "success", 1),
		"time":      strings.Replace(string(raw), `"at":"`+old, `"at":"2999`, 1),
		"renamed":   string(raw),
		"other id":  strings.Replace(string(raw), id1, id2, 1),
		"empty":     "",
		"no body":   "{}",
		"no record": "{}\n{}",
	} {
		t.Run(name, func(t *testing.T) {
			write(s, id2, text)
			if name == "time" {
				write(s, id2, strings.Replace(text, id1, id2, 1))
			}
			wantErr(t, s, id2, ErrInvalid)
		})
	}
	t.Run("time of the same record", func(t *testing.T) {
		write(s, id1, strings.Replace(string(raw), `"at":"`+old, `"at":"2999`, 1))
		wantErr(t, s, id1, ErrInvalid)
		write(s, id1, string(raw))
	})

	other := open(t, data) // the same user, another project
	write(other, id1, string(raw))
	wantErr(t, other, id1, ErrInvalid)
	stranger := &Store{Dir: s.Dir, Seal: &scripts.UserApprovals{DataDir: t.TempDir(), Project: filepath.Dir(filepath.Dir(s.Dir))}}
	wantErr(t, stranger, id1, ErrInvalid)

	if err := os.Remove(s.path(id2)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(s.path(id1), s.path(id2)); err == nil {
		wantErr(t, s, id2, ErrInvalid)
	}
}

func TestRetention(t *testing.T) {
	s := open(t, t.TempDir())
	now := time.Now()
	s.Now = func() time.Time { return now }
	if err := s.Put(id1, Meta{}, []byte("old")); err != nil {
		t.Fatal(err)
	}
	now = now.Add(MaxAge + time.Minute)
	wantErr(t, s, id1, ErrExpired) // still on disk, and no longer counts
	if err := s.Put("op_000000000002", Meta{}, []byte("new")); err != nil {
		t.Fatal(err)
	}
	wantErr(t, s, id1, ErrNotFound)

	// By number, the oldest first, and other files are left alone.
	now = time.Now()
	stay := filepath.Join(s.Dir, folder, "notes.txt")
	if err := os.WriteFile(stay, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for i := range MaxRuns + 3 {
		id := fmt.Sprintf("op_%012x", 100+i)
		if err := s.Put(id, Meta{}, []byte("x")); err != nil {
			t.Fatal(err)
		}
		at := now.Add(time.Duration(i-1000) * time.Second)
		if err := os.Chtimes(s.path(id), at, at); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := filepath.Glob(filepath.Join(s.Dir, folder, "op_*.json"))
	if len(list) != MaxRuns {
		t.Errorf("%d records", len(list))
	}
	wantErr(t, s, fmt.Sprintf("op_%012x", 100), ErrNotFound)
	if _, _, err := s.Get(fmt.Sprintf("op_%012x", 100+MaxRuns+2)); err != nil {
		t.Errorf("the newest is gone: %v", err)
	}
	if _, err := os.Stat(stay); err != nil {
		t.Error("removed a file that isn't a record")
	}

	// By size.
	for i := range 10 {
		if err := s.Put(fmt.Sprintf("op_%012x", 5000+i), Meta{}, make([]byte, maxOne-1000)); err != nil {
			t.Fatal(err)
		}
	}
	list, _ = filepath.Glob(filepath.Join(s.Dir, folder, "op_*.json"))
	var size int64
	for _, f := range list {
		if fi, err := os.Stat(f); err == nil {
			size += fi.Size()
		}
	}
	if size > MaxBytes {
		t.Errorf("%d bytes kept", size)
	}
}

func TestNewest(t *testing.T) {
	s := open(t, t.TempDir())
	if list, n, err := s.Newest(5); list != nil || n != 0 || err != nil {
		t.Errorf("%v %d %v", list, n, err)
	}
	if _, err := os.Stat(s.Dir); err == nil {
		t.Error("reading made a folder")
	}
	for i := range 3 {
		id := fmt.Sprintf("op_%012x", i)
		if err := s.Put(id, Meta{}, []byte("x")); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(time.Duration(i-5) * time.Hour)
		if err := os.Chtimes(s.path(id), at, at); err != nil {
			t.Fatal(err)
		}
	}
	// A changed record is still named; Get refuses it.
	if err := os.WriteFile(s.path("op_000000000002"), []byte("{}\nchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
	list, n, err := s.Newest(2)
	if err != nil || n != 3 || len(list) != 2 || list[0].ID != "op_000000000002" || list[1].ID != "op_000000000001" {
		t.Errorf("%+v %d %v", list, n, err)
	}
}
