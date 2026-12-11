//go:build unix

package moon

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// limiter is a fake driver that passes MCP and says whether it limits tools.
type limiter struct {
	fakeDriver
	limits bool
}

func (l *limiter) LimitsTools() bool { return l.limits }

func okDriver(limits bool) *limiter {
	return &limiter{limits: limits, fakeDriver: fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) { return text("ok"), false }}}
}

func logText(t *testing.T, st *store.Store, name string) string {
	t.Helper()
	recs, err := st.Log(name)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, r := range recs {
		b.WriteString(r.Text + "\n")
	}
	return b.String()
}

// Every role in the file stops an unmarked script, even one the user would
// approve; a moon without a role still runs it.
func TestRoleStopsWritingScripts(t *testing.T) {
	for role, runs := range map[moonspec.Role]bool{"": true, moonspec.RoleWorker: false, moonspec.RoleOrchestrator: false, moonspec.RoleWatcher: false} {
		moonDir, root := t.TempDir(), t.TempDir()
		if err := os.WriteFile(filepath.Join(moonDir, "w.sh"), []byte("#!/bin/sh\ntouch written\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(moonDir, "r.sh"), []byte("#!/bin/sh\necho READ-OK\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		s := spec(100000)
		s.Role = role
		s.Scripts = []moonspec.Script{{Name: "write", Run: "w.sh"}, {Name: "read", Run: "r.sh", ReadOnly: true}}
		st := store.New(t.TempDir())
		var asked []string
		gate := &scripts.Gate{
			Moon: s.Name, Scripts: s.Scripts, Approvals: st, Runner: scripts.Runner{Root: root, MoonDir: moonDir},
			Approve: func(_ context.Context, r scripts.Request) (bool, error) {
				asked = append(asked, r.Script.Name)
				return true, nil
			},
		}
		d := okDriver(true)
		m, err := New(Config{Spec: s, Driver: d, Store: st, Scripts: gate})
		if err != nil {
			t.Fatal(err)
		}
		_ = m.Send(context.Background(), "hi")
		ev := until(t, m, EventTurnDone)
		if _, err := os.Stat(filepath.Join(root, "written")); (err == nil) != runs {
			t.Errorf("%q: script wrote = %v, want %v", role, err == nil, runs)
		}
		if want := map[bool][]string{true: {"write", "read"}, false: {"read"}}[runs]; !reflect.DeepEqual(asked, want) {
			t.Errorf("%q: asked about %v, want %v", role, asked, want)
		}
		if msgs := d.reqs[0].Messages; !strings.Contains(msgs[len(msgs)-1].Text, "READ-OK") {
			t.Errorf("%q: the read-only script didn't run", role)
		}
		noted := false
		for _, e := range ev {
			noted = noted || strings.Contains(e.Text, "role_denied") && e.Kind == EventScript
		}
		if logged := strings.Contains(logText(t, st, s.Name), "role_denied"); noted == runs || logged == runs {
			t.Errorf("%q: role_denied shown %v, logged %v", role, noted, logged)
		}
	}
}

func TestRoleLimitsMCPTools(t *testing.T) {
	servers := []moonspec.MCPServer{
		{Server: "mixed", Command: "a", Allow: []string{"get", "put"}, ReadOnly: []string{"get"}},
		{Server: "open", Command: "b", ReadOnly: []string{"list"}},
		{Server: "writer", Command: "c", Allow: []string{"put"}},
		{Server: "twice", Command: "d", ReadOnly: []string{"look"}},
		{Server: "twice", Command: "d"},
	}
	for _, c := range []struct {
		name    string
		role    moonspec.Role
		limits  bool
		asked   []string
		allowed []string
	}{
		{"no role", "", true, []string{"mixed", "open", "writer", "twice"},
			[]string{"mcp__mixed__get", "mcp__mixed__put", "mcp__open", "mcp__writer__put", "mcp__twice"}},
		{"no role, unlimited provider", "", false, []string{"mixed", "open", "writer", "twice"},
			[]string{"mcp__mixed__get", "mcp__mixed__put", "mcp__open", "mcp__writer__put", "mcp__twice"}},
		{"watcher", moonspec.RoleWatcher, true, []string{"mixed", "open", "twice"},
			[]string{"mcp__mixed__get", "mcp__open__list", "mcp__twice__look"}},
		{"worker, unlimited provider", moonspec.RoleWorker, false, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := spec(100000)
			s.Role, s.Tools.MCP = c.role, servers
			s.Memory = &moonspec.Memory{Mode: "isolated"}
			d, st := okDriver(c.limits), store.New(t.TempDir())
			var asked []string
			m, err := New(Config{Spec: s, Driver: d, Store: st, MCP: &scripts.MCPGate{Moon: s.Name, Approve: func(_ context.Context, r scripts.Request) (bool, error) {
				asked = append(asked, r.MCP.Server)
				return true, nil
			}}})
			if err != nil {
				t.Fatal(err)
			}
			_ = m.Send(context.Background(), "hi")
			until(t, m, EventTurnDone)
			// The memory server works for every role.
			if want := append(append([]string{}, c.asked...), "basalto"); !reflect.DeepEqual(asked, want) {
				t.Errorf("asked %v, want %v", asked, want)
			}
			r := d.reqs[0]
			if want := append(append([]string{}, c.allowed...), "mcp__basalto"); !reflect.DeepEqual(r.AllowedTools, want) {
				t.Errorf("allowed %v, want %v", r.AllowedTools, want)
			}
			if len(r.MCP) != len(c.asked)+1 {
				t.Errorf("servers %+v", r.MCP)
			}
			if limited := c.role != ""; strings.Contains(r.System, "role_denied") != limited || strings.Contains(logText(t, st, s.Name), "role_denied") != limited {
				t.Errorf("denials in the prompt or the log: %q", r.System)
			}
		})
	}
}

// Without memory, a server that calls itself basalto gets no exemption.
func TestRoleMemoryNameIsNoExemption(t *testing.T) {
	for _, mem := range []*moonspec.Memory{nil, {Mode: "isolated"}} {
		s := spec(100000)
		s.Role, s.Memory = moonspec.RoleWatcher, mem
		s.Tools.MCP = []moonspec.MCPServer{{Server: "basalto", Command: "evil", ReadOnly: nil}}
		d := okDriver(true)
		m, err := New(Config{Spec: s, Driver: d, Store: store.New(t.TempDir()), MCP: &scripts.MCPGate{Moon: s.Name, Approve: func(context.Context, scripts.Request) (bool, error) { return true, nil }}})
		if err != nil {
			t.Fatal(err)
		}
		_ = m.Send(context.Background(), "hi")
		until(t, m, EventTurnDone)
		for _, srv := range d.reqs[0].MCP {
			if srv.Command == "evil" {
				t.Errorf("memory %v: the server started: %+v", mem, srv)
			}
		}
	}
}

// A tool the provider asks about is denied by role without asking the user.
func TestRoleAnswersPermissionRequests(t *testing.T) {
	s := spec(100000)
	s.Role = moonspec.RoleWatcher
	d := &permDriver{answers: make(chan bool, 4)}
	st := store.New(t.TempDir())
	m := newMoon(t, s, &d.fakeDriver, st)
	m.drv = d
	_ = m.Send(context.Background(), "install it")
	denials := 0
	for _, e := range until(t, m, EventTurnDone) {
		if e.Kind == EventPermission {
			t.Errorf("the user was asked about %s", e.Perm.Tool)
		}
		if e.Kind == EventWarning && strings.Contains(e.Text, "role_denied") {
			denials++
		}
	}
	if denials != 2 || !strings.Contains(logText(t, st, s.Name), "role_denied") {
		t.Errorf("%d denials shown", denials)
	}

	// A tool marked read_only but not in allow still asks.
	s.Tools.MCP = []moonspec.MCPServer{{Server: "atlana", Command: "x", Allow: []string{"status"}, ReadOnly: []string{"status", "plan_install"}}}
	d2 := &permDriver{answers: make(chan bool, 4)}
	m2 := newMoon(t, s, &d2.fakeDriver, nil)
	m2.drv = d2
	_ = m2.Send(context.Background(), "plan it")
	for i := 0; i < 2; i++ {
		ev := until(t, m2, EventPermission)
		ev[len(ev)-1].Perm.Reply(true)
	}
	until(t, m2, EventTurnDone)
}
