package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

type fakeRoles struct {
	info    map[string]RoleInfo
	alerts  []watch.Alert
	paused  []string
	resumed []string
	fail    error
}

func (f *fakeRoles) Info(moon string) RoleInfo { return f.info[moon] }
func (f *fakeRoles) Pause(moon string) error {
	if f.fail != nil {
		return f.fail
	}
	f.paused = append(f.paused, moon)
	return nil
}
func (f *fakeRoles) Resume(moon string) (bool, error) {
	if f.fail != nil {
		return false, f.fail
	}
	f.resumed = append(f.resumed, moon)
	return f.info[moon].Paused, nil
}
func (f *fakeRoles) Alerts(n int) ([]watch.Alert, error) {
	if len(f.alerts) > n {
		return f.alerts[len(f.alerts)-n:], nil
	}
	return f.alerts, nil
}

// roledMoon is a fake moon whose file sets a role.
type roledMoon struct {
	*fakeMoon
	role moonspec.Role
}

func (r roledMoon) Spec() moonspec.Moon {
	s := r.fakeMoon.Spec()
	s.Role = r.role
	return s
}

func rolesModel(r *fakeRoles) *Model {
	m := model(roledMoon{newFake("moon-a"), moonspec.RoleWorker}, roledMoon{newFake("moon-w"), moonspec.RoleWatcher}, newFake("moon-c"))
	WithRoles(r)(m)
	// What the first poll reads.
	msg := m.pollRoles(0)()
	m.Update(msg)
	return m
}

func TestRolesFrame(t *testing.T) {
	r := &fakeRoles{info: map[string]RoleInfo{
		"moon-a": {Stream: "us-1-s2", Paused: true, PausedBy: "watcher", Reason: "an Anthropic API key in the reply"},
	}}
	m := rolesModel(r)
	out := frame(m)
	golden.RequireEqual(t, out)
	for _, want := range []string{"⏸ moon-a", "  worker · us-1-s2", "claude · watcher", "paused (watcher): an Anthropic API key"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "moon-c\n  claude ·") {
		t.Errorf("a moon without a role shows one:\n%s", out)
	}
}

func TestRolesPollAgain(t *testing.T) {
	m := rolesModel(&fakeRoles{})
	if cmd := m.onRoles(rolesMsg{}); cmd == nil {
		t.Fatal("no next poll")
	}
	if cmd := model(newFake("x")).pollRoles(0); cmd != nil {
		t.Fatal("polls without roles")
	}
}

func TestPauseAndResume(t *testing.T) {
	r := &fakeRoles{info: map[string]RoleInfo{}}
	m := rolesModel(r)
	command(m, "/pause")
	if len(r.paused) != 1 || r.paused[0] != "moon-a" || !m.roleInfo["moon-a"].Paused {
		t.Fatalf("paused %v, info %v", r.paused, m.roleInfo)
	}
	if !strings.Contains(frame(m), "paused (you)") {
		t.Errorf("status:\n%s", frame(m))
	}
	r.info["moon-a"] = RoleInfo{Paused: true, PausedBy: "user"}
	command(m, "/resume @moon-a")
	if len(r.resumed) != 1 || m.roleInfo["moon-a"].Paused {
		t.Fatalf("resumed %v", r.resumed)
	}
	command(m, "/pause moon-zz")
	if !strings.Contains(frame(m), "no moon named moon-zz") || len(r.paused) != 1 {
		t.Errorf("unknown moon:\n%s", frame(m))
	}
}

func TestResumeWatcherPauseAsksFirst(t *testing.T) {
	r := &fakeRoles{info: map[string]RoleInfo{"moon-a": {Paused: true, PausedBy: "watcher", Reason: "an API key"}}}
	m := rolesModel(r)
	command(m, "/resume")
	if len(r.resumed) != 0 || !strings.Contains(frame(m), "Replace the key first") {
		t.Fatalf("resumed without asking: %v\n%s", r.resumed, frame(m))
	}
	command(m, "/resume")
	if len(r.resumed) != 1 {
		t.Fatalf("second /resume didn't resume: %v", r.resumed)
	}
}

func TestPauseError(t *testing.T) {
	r := &fakeRoles{info: map[string]RoleInfo{}, fail: errors.New("disk full")}
	m := rolesModel(r)
	command(m, "/pause")
	if !strings.Contains(frame(m), "can't pause moon-a: disk full") || m.roleInfo["moon-a"].Paused {
		t.Errorf("error:\n%s", frame(m))
	}
}

func TestRolesOff(t *testing.T) {
	m := model(newFake("moon-a"))
	for _, c := range []string{"/pause", "/resume", "/alerts"} {
		command(m, c)
		if !strings.Contains(frame(m), "roles aren't available") {
			t.Errorf("%s without roles:\n%s", c, frame(m))
		}
		m.ta.Reset()
	}
}

func TestAlerts(t *testing.T) {
	ts := time.Date(2026, 12, 11, 10, 0, 0, 0, time.Local)
	r := &fakeRoles{info: map[string]RoleInfo{}}
	for i := range 25 {
		mo := "moon-a"
		if i%2 == 1 {
			mo = "moon-w"
		}
		r.alerts = append(r.alerts, watch.Alert{TS: ts.Add(time.Duration(i) * time.Minute), Moon: mo, Rule: watch.TestFail, Summary: "failing tests in reply", Action: watch.Alerted})
	}
	m := rolesModel(r)
	command(m, "/alerts")
	text := m.chats["moon-a"].entries[len(m.chats["moon-a"].entries)-1].text
	if !strings.HasPrefix(text, "last 20 alert(s):") || !strings.Contains(text, "10:05") || strings.Contains(text, "10:04") {
		t.Errorf("all:\n%s", text)
	}
	command(m, "/alerts @moon-w")
	text = m.chats["moon-a"].entries[len(m.chats["moon-a"].entries)-1].text
	if !strings.HasPrefix(text, "last 12 alert(s):") || strings.Contains(text, "moon-a") {
		t.Errorf("filtered:\n%s", text)
	}
	golden.RequireEqual(t, frame(m))
	r.alerts = nil
	command(m, "/alerts")
	if !strings.Contains(frame(m), "no alerts") {
		t.Errorf("empty:\n%s", frame(m))
	}
}
