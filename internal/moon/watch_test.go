package moon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// leak looks like a key; it is built here so the file holds none.
var leak = "sk-ant-" + "api03-" + "Zk3Qw9Lr7Tn2Vb8Xc4Mj6Hp1Sd5Gf0Ya"

type watched struct {
	*Moon
	t   *testing.T
	dir string
	d   *fakeDriver
}

func watchedMoon(t *testing.T, budget int, on bool, reply func(n int) ([]provider.Event, bool)) watched {
	t.Helper()
	dir := t.TempDir()
	s := spec(100000)
	s.Budget.MaxTokensPerSession = budget
	d := &fakeDriver{reply: func(n int, _ provider.Request) ([]provider.Event, bool) { return reply(n) }}
	c := Config{Spec: s, Driver: d, Store: store.New(dir)}
	if on {
		c.Alerts = dir
	}
	m, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	return watched{m, t, dir, d}
}

// turn sends text and returns the event that ended the turn.
func (w watched) turn(text string) Event {
	w.t.Helper()
	if err := w.Send(context.Background(), text); err != nil {
		w.t.Fatal(err)
	}
	var end Event
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e := <-w.Events():
			switch e.Kind {
			case EventTurnDone, EventCancelled, EventError:
				end = e
			case EventState:
				if e.State == Idle || e.State == Error {
					return end
				}
			}
		case <-timeout:
			w.t.Fatal("the turn didn't end")
		}
	}
}

func (w watched) alerts(want ...string) {
	w.t.Helper()
	as, err := watch.Last(w.dir, 99)
	if err != nil {
		w.t.Fatal(err)
	}
	var got []string
	for _, a := range as {
		got = append(got, a.Rule+" "+a.Action)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		w.t.Errorf("alerts %q, want %q", got, want)
	}
}

// noLeak fails when any file of the moon holds the secret.
func (w watched) noLeak() {
	w.t.Helper()
	_ = filepath.WalkDir(w.dir, func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), leak) {
				w.t.Errorf("%s holds the secret", p)
			}
		}
		return nil
	})
}

func TestSecretInMessageIsNotSent(t *testing.T) {
	w := watchedMoon(t, 0, true, func(int) ([]provider.Event, bool) { return text("fine"), false })
	if e := w.turn("my key is " + leak); e.Kind != EventCancelled {
		t.Errorf("ended with %+v", e)
	}
	if len(w.d.reqs) != 0 {
		t.Error("the secret went to the provider")
	}
	w.alerts("secret_leak paused")
	w.noLeak()
	// Paused, also after a restart, until it is resumed.
	again, err := New(Config{Spec: spec(100000), Driver: w.d, Store: store.New(w.dir)})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []*Moon{w.Moon, again} {
		if err := m.Send(context.Background(), "hi"); err == nil || !strings.Contains(err.Error(), "Anthropic API key in your message") {
			t.Errorf("send while paused: %v", err)
		}
		if m.CheckBudget() == nil {
			t.Error("a paused moon may speak in a group")
		}
	}
	if was, err := store.New(w.dir).Resume("moon-a"); !was || err != nil {
		t.Fatal(was, err)
	}
	if e := w.turn("go on"); e.Kind != EventTurnDone {
		t.Fatalf("after resume: %+v", e)
	}
	for _, m := range w.d.reqs[0].Messages {
		if strings.Contains(m.Text, leak) {
			t.Error("the history still holds the secret")
		}
	}
}

func TestSecretInWorkPauses(t *testing.T) {
	tool := func(k provider.EventKind, in, out string) []provider.Event {
		return []provider.Event{{Kind: k, Tool: &provider.ToolInfo{Name: "t", Input: in, Output: out}}}
	}
	for name, evs := range map[string][]provider.Event{
		"reply":  text("it is " + leak),
		"call":   tool(provider.EventToolCall, leak, ""),
		"result": tool(provider.EventToolResult, "", leak),
		"permission": {{Kind: provider.EventPermissionRequest, Perm: &provider.Permission{
			Tool: "t", Summary: leak, Reply: func(bool) {}}}},
	} {
		// The provider hangs after the leak: only the pause ends the turn.
		w := watchedMoon(t, 0, true, func(int) ([]provider.Event, bool) { return evs, name != "reply" })
		if e := w.turn("go"); e.Kind != EventCancelled {
			t.Errorf("%s: ended with %+v", name, e)
		}
		if _, p := store.New(w.dir).Paused("moon-a"); !p {
			t.Errorf("%s: not paused", name)
		}
		w.alerts("secret_leak paused")
		w.noLeak()
	}
}

func TestSofterSignalsOnlyAlert(t *testing.T) {
	w := watchedMoon(t, 100, true, func(n int) ([]provider.Event, bool) {
		if n > 0 {
			return []provider.Event{{Kind: provider.EventTextDelta, Text: "x"}, {Kind: provider.EventUsage, Usage: &provider.Usage{In: 70, Out: 5}}}, false
		}
		call := provider.Event{Kind: provider.EventToolCall, Tool: &provider.ToolInfo{Name: "sh", Input: "git push --force"}}
		return append([]provider.Event{call, call, {Kind: provider.EventToolResult, Tool: &provider.ToolInfo{Name: "sh", Output: "--- FAIL: TestX"}}}, text("done")...), false
	})
	for range 2 {
		if e := w.turn("go"); e.Kind != EventTurnDone {
			t.Fatalf("%+v", e)
		}
	}
	w.alerts("dangerous_cmd alerted", "test_fail alerted", "token_burn alerted")
	off := watchedMoon(t, 0, false, func(int) ([]provider.Event, bool) { return text(leak), false })
	if e := off.turn("go"); e.Kind != EventTurnDone {
		t.Errorf("without a watcher: %+v", e)
	}
	off.alerts()
}

// `moons pause` in another terminal ends a running turn.
func TestPauseFromOutside(t *testing.T) {
	w := watchedMoon(t, 0, false, func(int) ([]provider.Event, bool) { return nil, true })
	time.AfterFunc(50*time.Millisecond, func() { _ = store.New(w.dir).Pause("moon-a", store.Pause{By: "user"}) })
	if e := w.turn("go"); e.Kind != EventCancelled {
		t.Errorf("%+v", e)
	}
	// A pause that can't be read is still a pause.
	if err := os.WriteFile(filepath.Join(w.dir, "moons", "moon-a", "pause.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := w.Send(context.Background(), "x"); err == nil {
		t.Error("a broken pause file let the moon go on")
	}
}

func TestGroupTurnsAreWatched(t *testing.T) {
	w := watchedMoon(t, 0, true, func(int) ([]provider.Event, bool) { return text("key: " + leak), false })
	mb := group.DriverMember{Spec: w.Spec(), Driver: w.d, Budget: w.Moon}
	got, _, err := mb.Ask(context.Background(), "topic", nil)
	if err != nil || strings.Contains(got, leak) {
		t.Errorf("%q %v", got, err)
	}
	w.alerts("secret_leak paused")
	if _, _, err := mb.Ask(context.Background(), "topic", nil); err == nil {
		t.Error("a paused moon spoke in the group")
	}
}
