//go:build unix

package cli

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
)

// The app's /pause and /resume use the same pause.json as `moons pause`.
func TestAppRolesPauseAndResume(t *testing.T) {
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir()}
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/dev/moon.yaml": moonFile("dev", "sonnet") + "role: worker\n",
		"moons/eye/moon.yaml": moonFile("eye", "sonnet") + "role: watcher\n",
	})
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{quiet{}}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	defer s.Close()
	r := s.Roles
	if r == nil || len(session.Options(t.Context(), s)) == 0 {
		t.Fatal("no roles in the session")
	}
	if in := r.Info("dev"); in.Paused || in.Stream != "" {
		t.Fatalf("fresh: %+v", in)
	}
	if err := r.Pause("dev"); err != nil {
		t.Fatal(err)
	}
	if code, o, e := run(env, "roles", "status"); code != ExitOK || !bytes.Contains([]byte(o+e), []byte("dev")) {
		t.Fatalf("roles status doesn't see the pause: %d %s%s", code, o, e)
	}
	if in := r.Info("dev"); !in.Paused || in.PausedBy != "user" {
		t.Fatalf("paused: %+v", in)
	}
	// A pause made by `moons pause` in another terminal shows too.
	if code, _, e := run(env, "pause", "eye"); code != ExitOK {
		t.Fatal(e)
	}
	if !r.Info("eye").Paused {
		t.Fatal("the app doesn't see a CLI pause")
	}
	if was, err := r.Resume("dev"); !was || err != nil || r.Info("dev").Paused {
		t.Fatalf("resume: %v %v", was, err)
	}
	if list, err := r.Alerts(20); err != nil || len(list) != 0 {
		t.Fatalf("alerts: %v %v", list, err)
	}
}
