//go:build unix

package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/workspace"
)

// lockEnv is a project in a repository of its own, with real Git.
func lockEnv(t *testing.T) (Env, string) {
	t.Helper()
	env, root := workspaceEnv(t)
	env.Cwd = filepath.Join(root, "app")
	id, err := (&App{Env: env}).repositoryID(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return env, id
}

func openApp(env Env, during func()) (int, string) {
	var errOut strings.Builder
	a := &App{Stdout: &errOut, Stderr: &errOut, Env: env, RunProgram: func(tea.Model) error { during(); return nil }}
	return a.Run(nil), errOut.String()
}

func TestWorkspaceKeepsSessionsOut(t *testing.T) {
	env, id := lockEnv(t)
	l, err := workspace.LockAlone(env.LogDir, id)
	if err != nil {
		t.Fatal(err)
	}
	before := diskState(t, env.Cwd)
	opened := false
	if code, out := openApp(env, func() { opened = true }); code != ExitError || opened || !strings.Contains(out, "moons attach") {
		t.Errorf("the app: %d, opened %v, %s", code, opened, out)
	}
	for _, args := range [][]string{{"serve"}, {"roles", "release", "moon-a"}, {"roles", "done", "moon-a"}} {
		if code, _, errOut := run(env, args...); code != ExitError || !strings.Contains(errOut, "workspace is using") {
			t.Errorf("%v: %d %s", args, code, errOut)
		}
	}
	sameDisk(t, "refused", before, diskState(t, env.Cwd))
	// Reading still works, and everything does once the workspace is gone.
	if code, _, errOut := run(env, "validate"); code != ExitOK {
		t.Errorf("validate: %d %s", code, errOut)
	}
	l.Close()
	if code, out := openApp(env, func() { opened = true }); code != ExitOK || !opened {
		t.Errorf("afterwards: %d, opened %v, %s", code, opened, out)
	}
}

func TestSessionsKeepAWorkspaceOut(t *testing.T) {
	env, id := lockEnv(t)
	alone := func(want error) {
		t.Helper()
		l, err := workspace.LockAlone(env.LogDir, id)
		if !errors.Is(err, want) {
			t.Errorf("a workspace got %v, want %v", err, want)
		}
		if l != nil {
			l.Close()
		}
	}
	// Two apps and a server, side by side as before.
	srv := startServe(t, env)
	code, out := openApp(env, func() {
		if code, out := openApp(env, func() { alone(workspace.ErrBusy) }); code != ExitOK {
			t.Errorf("the second app: %d %s", code, out)
		}
		alone(workspace.ErrBusy)
	})
	if code != ExitOK {
		t.Errorf("the first app: %d %s", code, out)
	}
	alone(workspace.ErrBusy) // the server is still there
	srv.shutdown(t)
	alone(nil)
}

// A worktree of the repository has the same lock.
func TestLockCoversWorktrees(t *testing.T) {
	env, id := lockEnv(t)
	tree := filepath.Join(t.TempDir(), "tree")
	if out, err := exec.Command("git", "-C", env.Cwd, "worktree", "add", "-q", tree).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	l, err := workspace.LockAlone(env.LogDir, id)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	env.Cwd = tree
	if code, out := openApp(env, func() {}); code != ExitError {
		t.Errorf("it opened in a worktree: %d %s", code, out)
	}
}

// Without a lock that works, moons opens as it always did.
func TestNoLockStopsNobody(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *Env){
		"no Git": func(_ *testing.T, e *Env) {
			e.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
		},
		"not a repository": func(t *testing.T, e *Env) {
			if err := os.RemoveAll(filepath.Join(e.Cwd, ".git")); err != nil {
				t.Fatal(err)
			}
		},
		"no state folder": func(_ *testing.T, e *Env) { e.LogDir = "" },
		"the folder can't be made": func(t *testing.T, e *Env) {
			if err := os.WriteFile(filepath.Join(e.LogDir, "locks"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			env, _ := lockEnv(t)
			change(t, &env)
			opened := false
			if code, out := openApp(env, func() { opened = true }); code != ExitOK || !opened {
				t.Errorf("%d, opened %v, %s", code, opened, out)
			}
		})
	}
}
