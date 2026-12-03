package moonspec

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newMoon(name string) Moon {
	return Moon{Name: name, Provider: "claude", Auth: "subscription",
		Context:  Context{MaxTokens: 100000},
		Goals:    Goals{Purpose: "Reviews UI changes.", Tasks: []string{"Review diffs"}},
		Channels: []string{"#frontend"}, Budget: Budget{MaxTokensPerSession: 50000}}
}

func TestWriteThenLoad(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "moons.yaml"), []byte("apiVersion: moons/v1\nchannels:\n  - name: \"#frontend\"\n"), 0o644)
	file, err := Write(root, newMoon("moon-ui"), []string{"#frontend"}, false)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Load([]Root{{Dir: root, Source: SourceProject}})
	if err != nil {
		t.Fatal(err)
	}
	l, ok := res.Find("moon-ui")
	if !ok || !l.Valid || !res.OK() {
		t.Fatalf("written moon doesn't load cleanly: %+v %v", l, res.Issues)
	}
	if l.Moon.Budget.MaxTokensPerSession != 50000 || l.Moon.Goals.Tasks[0] != "Review diffs" || l.Moon.Channels[0] != "#frontend" {
		t.Errorf("round trip lost fields: %+v", l.Moon)
	}
	b, _ := os.ReadFile(file)
	if strings.Contains(string(b), "auth:") || strings.Contains(string(b), "skills") {
		t.Errorf("unset fields written:\n%s", b)
	}
}

func TestWriteAsksBeforeOverwriting(t *testing.T) {
	root := t.TempDir()
	if _, err := Write(root, newMoon("moon-ui"), []string{"#frontend"}, false); err != nil {
		t.Fatal(err)
	}
	m := newMoon("moon-ui")
	m.Goals.Purpose = "Something else."
	if _, err := Write(root, m, []string{"#frontend"}, false); !errors.Is(err, ErrExists) {
		t.Fatalf("got %v, want ErrExists", err)
	}
	file, err := Write(root, m, []string{"#frontend"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), "Something else.") {
		t.Errorf("not overwritten:\n%s", b)
	}
}

func TestWriteRejectsInvalidMoons(t *testing.T) {
	root := t.TempDir()
	bad := newMoon("Bad Name")
	_, err := Write(root, bad, []string{"#frontend"}, false)
	if !IsInvalid(err) || !strings.Contains(err.Error(), "name") {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "moons", "Bad Name")); !os.IsNotExist(err) {
		t.Error("a failed write left its folder behind")
	}
	_, err = Write(root, newMoon("moon-x"), nil, false) // #frontend not declared
	if !IsInvalid(err) || !strings.Contains(err.Error(), "#frontend") {
		t.Fatalf("undeclared channel: %v", err)
	}
	if _, err := os.Stat(File(root, "moon-x")); !os.IsNotExist(err) {
		t.Error("an invalid moon was written")
	}
}
