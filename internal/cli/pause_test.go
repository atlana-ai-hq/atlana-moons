//go:build unix

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// With a watcher in the project, a leak pauses the other moons, not the
// watcher; the commands show it and end it.
func TestWatcherPausesAndResume(t *testing.T) {
	leak := "sk-ant-" + "api03-" + "Zk3Qw9Lr7Tn2Vb8Xc4Mj6Hp1Sd5Gf0Ya"
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir()}
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/dev/moon.yaml": moonFile("dev", "sonnet"),
		"moons/eye/moon.yaml": moonFile("eye", "sonnet") + "role: watcher\n",
	})
	expect := func(want int, text string, args ...string) string {
		t.Helper()
		code, out, errOut := run(env, args...)
		if code != want || !strings.Contains(out+errOut, text) {
			t.Fatalf("%v: exit %d, want %d with %q\n%s%s", args, code, want, text, out, errOut)
		}
		return out
	}
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{quiet{}}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok || len(s.Moons()) != 2 {
		t.Fatal(out.String())
	}
	defer s.Close()
	for _, m := range s.Moons() {
		if err := m.Send(context.Background(), "key "+leak); err != nil {
			t.Fatal(err)
		}
		for i := 0; m.State() != moon.Idle; i++ {
			if i == 500 {
				t.Fatalf("%s is %s", m.Name(), m.State())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	expect(ExitOK, "dev is paused: Anthropic API key in your message", "roles", "status")
	js := expect(ExitOK, "", "roles", "status", "--json")
	var st struct{ Paused, Alerts []map[string]any }
	if err := json.Unmarshal([]byte(js), &st); err != nil || len(st.Paused) != 1 || len(st.Alerts) != 1 || st.Alerts[0]["target_moon"] != "dev" || strings.Contains(js, leak) {
		t.Fatalf("%v %s", err, js)
	}
	expect(ExitOK, "dev can go on", "resume", "dev")
	expect(ExitOK, "dev isn't paused", "resume", "dev")
	expect(ExitOK, "Last alerts:", "roles", "status")
	expect(ExitOK, "eye is paused", "pause", "eye")
	expect(ExitOK, "eye is paused;", "roles", "status")
	expect(ExitError, "no moon named nope", "pause", "nope")
	expect(ExitInvalid, "usage: moons pause", "pause")
	expect(ExitInvalid, "usage: moons resume", "resume", "--all")
}
