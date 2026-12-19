package installer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func read(t *testing.T, root, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInstall(t *testing.T) {
	root := t.TempDir()
	if err := Install(root, map[string]string{"a": "1", "b": "2"}); err != nil {
		t.Fatal(err)
	}
	if read(t, root, "a") != "1" || read(t, root, "b") != "2" {
		t.Error("files not written")
	}
	if err := Recover(root); err != nil {
		t.Errorf("nothing to recover: %v", err)
	}
}

func TestRecoverRestoresChangedFile(t *testing.T) {
	root := t.TempDir()
	if err := Install(root, map[string]string{"a": "old"}); err != nil {
		t.Fatal(err)
	}
	Interrupt = func(s string) error {
		if s == "install b" {
			return errors.New("crash")
		}
		return nil
	}
	defer func() { Interrupt = nil }()
	if err := Install(root, map[string]string{"a": "new", "b": "new"}); err == nil {
		t.Fatal("not interrupted")
	}
	if err := Recover(root); err != nil {
		t.Fatal(err)
	}
	if got := read(t, root, "a"); got != "old" {
		t.Errorf("a = %q", got)
	}
}
