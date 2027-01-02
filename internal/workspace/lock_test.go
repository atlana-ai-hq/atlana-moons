//go:build unix

package workspace

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var id = strings.Repeat("a", 64)

// TestMain also is the other process of the tests below: it takes the lock,
// says so, and holds it until its input closes or it is killed.
func TestMain(m *testing.M) {
	if dir := os.Getenv("MOONS_TEST_LOCK_DIR"); dir != "" {
		take := LockShared
		if os.Getenv("MOONS_TEST_LOCK_ALONE") != "" {
			take = LockAlone
		}
		if _, err := take(dir, id); err != nil {
			os.Stdout.WriteString("refused\n")
			os.Exit(0)
		}
		os.Stdout.WriteString("held\n")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// other starts a process that tries to take the lock, and returns what it said.
func other(t *testing.T, dir string, alone bool) (*exec.Cmd, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "MOONS_TEST_LOCK_DIR="+dir)
	if alone {
		cmd.Env = append(cmd.Env, "MOONS_TEST_LOCK_ALONE=1")
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return cmd, strings.TrimSpace(line)
}

func TestLockBetweenProcesses(t *testing.T) {
	for _, c := range []struct {
		first, second bool // alone?
		want          error
	}{{true, true, ErrBusy}, {true, false, ErrBusy}, {false, true, ErrBusy}, {false, false, nil}} {
		dir := t.TempDir()
		cmd, said := other(t, dir, c.first)
		if said != "held" {
			t.Fatalf("the first got %q", said)
		}
		take := LockShared
		if c.second {
			take = LockAlone
		}
		start := time.Now()
		l, err := take(dir, id)
		if !errors.Is(err, c.want) {
			t.Errorf("%+v: %v", c, err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%+v: waited %v", c, d)
		}
		if l != nil {
			l.Close()
		}
		// A crash frees it.
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		l, err = LockAlone(dir, id)
		if err != nil {
			t.Errorf("%+v: after a crash: %v", c, err)
			continue
		}
		if _, said := other(t, dir, c.second); said != "refused" {
			t.Errorf("%+v: another process got %q", c, said)
		}
		l.Close()
	}
}

// Of many that start at once, exactly one wins.
func TestLockRace(t *testing.T) {
	dir := t.TempDir()
	got := make(chan *Lock, 20)
	for range cap(got) {
		go func() {
			l, err := LockAlone(dir, id)
			if err != nil && !errors.Is(err, ErrBusy) {
				t.Error(err)
			}
			got <- l
		}()
	}
	won := 0
	for range cap(got) {
		if l := <-got; l != nil {
			won++
			defer l.Close()
		}
	}
	if won != 1 {
		t.Errorf("%d have it alone", won)
	}
}

func TestLockNoticesItWasReplaced(t *testing.T) {
	dir := t.TempDir()
	l, err := LockAlone(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.Check(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "locks", id+".lock")); err != nil {
		t.Fatal(err)
	}
	if err := l.Check(); !errors.Is(err, ErrLost) {
		t.Errorf("deleted: %v", err)
	}
	l2, err := LockAlone(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	if err := l.Check(); !errors.Is(err, ErrLost) {
		t.Errorf("replaced: %v", err)
	}
}

func TestLockRefusals(t *testing.T) {
	for _, bad := range []string{"", "../x", strings.Repeat("A", 64), id + "/x"} {
		if _, err := LockAlone(t.TempDir(), bad); err == nil {
			t.Errorf("%q was taken as an ID", bad)
		}
	}
	if _, err := LockAlone("", id); err == nil {
		t.Error("no state folder, and it locked something")
	}
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "locks"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "locks", id+".lock")); err != nil {
		t.Fatal(err)
	}
	if _, err := LockAlone(dir, id); err == nil {
		t.Error("a link was locked")
	}
	a, err := LockAlone(t.TempDir(), id)
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
}
