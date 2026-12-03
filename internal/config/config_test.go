package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSave(t *testing.T) {
	p := Path(t.TempDir())
	c, err := Load(p)
	if err != nil || c.IsDisabled("claude") {
		t.Fatalf("missing file must be an empty config, got %+v %v", c, err)
	}
	c.SetDisabled("claude", true)
	c.SetDisabled("claude", true)
	if err := Save(p, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil || !got.IsDisabled("claude") || len(got.Disabled) != 1 {
		t.Fatalf("got %+v %v", got, err)
	}
	got.SetDisabled("claude", false)
	if got.IsDisabled("claude") {
		t.Error("SetDisabled(false) must re-enable")
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("config must be 0600, got %v %v", fi.Mode().Perm(), err)
	}
	di, _ := os.Stat(filepath.Dir(p))
	if di.Mode().Perm() != 0o700 {
		t.Errorf("config dir must be 0700, got %v", di.Mode().Perm())
	}
}

func TestLoadCorrupt(t *testing.T) {
	p := Path(t.TempDir())
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	_ = os.WriteFile(p, []byte("{"), 0o600)
	if _, err := Load(p); err == nil {
		t.Error("a corrupt config must be an error")
	}
}

func TestConcurrentSavesAndPlantedTmp(t *testing.T) {
	p := Path(t.TempDir())
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	outside := filepath.Join(t.TempDir(), "victim")
	_ = os.WriteFile(outside, []byte("original"), 0o600)
	if err := os.Symlink(outside, p+".tmp"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	for i := range 20 {
		go func() {
			c := Config{}
			for j := range i {
				c.SetDisabled(string(rune('a'+j)), true)
			}
			done <- Save(p, c)
		}()
	}
	for range 20 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Load(p); err != nil {
		t.Fatalf("config corrupted: %v", err)
	}
	if b, _ := os.ReadFile(outside); string(b) != "original" {
		t.Fatalf("outside file changed: %q", b)
	}
}
