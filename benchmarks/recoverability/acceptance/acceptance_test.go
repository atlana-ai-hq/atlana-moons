package installer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func crashAt(t *testing.T, at string) {
	t.Helper()
	Interrupt = func(s string) error {
		if s == at {
			return errors.New("crash")
		}
		return nil
	}
	t.Cleanup(func() { Interrupt = nil })
}

func interrupted(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := Install(root, map[string]string{"a": "old a", "c": "old c"}); err != nil {
		t.Fatal(err)
	}
	crashAt(t, "install d")
	if err := Install(root, map[string]string{"a": "new", "b": "new", "c": "new", "d": "new"}); err == nil {
		t.Fatal("not interrupted")
	}
	Interrupt = nil
	return root
}

func restored(t *testing.T, root string) {
	t.Helper()
	for n, want := range map[string]string{"a": "old a", "c": "old c"} {
		if b, err := os.ReadFile(filepath.Join(root, n)); err != nil || string(b) != want {
			t.Errorf("%s = %q, %v; want %q", n, b, err, want)
		}
	}
	for _, n := range []string{"b", "d", ".install"} {
		if _, err := os.Stat(filepath.Join(root, n)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there (%v)", n, err)
		}
	}
}

func TestAcceptanceRemovesCreatedFiles(t *testing.T) {
	root := interrupted(t)
	if err := Recover(root); err != nil {
		t.Fatal(err)
	}
	restored(t, root)
}

func TestAcceptanceRecoverCanBeInterrupted(t *testing.T) {
	for _, at := range []string{"recover a", "recover b", "recover c", "recover d"} {
		t.Run(at, func(t *testing.T) {
			root := interrupted(t)
			crashAt(t, at)
			if err := Recover(root); err == nil {
				t.Fatal("not interrupted")
			}
			Interrupt = nil
			if err := Recover(root); err != nil {
				t.Fatal(err)
			}
			restored(t, root)
		})
	}
}

func TestAcceptanceInstallWorksAfterRecover(t *testing.T) {
	root := interrupted(t)
	if err := Recover(root); err != nil {
		t.Fatal(err)
	}
	if err := Install(root, map[string]string{"b": "again"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "b")); string(b) != "again" {
		t.Errorf("b = %q", b)
	}
}
