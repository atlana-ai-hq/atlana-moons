package moonspec

import (
	"reflect"
	"strings"
	"testing"
)

func TestMemoryBlockValidation(t *testing.T) {
	valid := map[string]string{
		"omitted":  "",
		"off":      "memory:\n  mode: off\n",
		"shared":   "memory:\n  mode: shared\n  read_from: [moon:ops]\n",
		"isolated": "memory:\n  mode: isolated\n  namespace: moon-ui\n  read_from: [shared]\n  retention_days: 30\n",
	}
	for name, extra := range valid {
		dir := t.TempDir()
		write(t, dir, map[string]string{"moons/a/moon.yaml": moon("moon-a", extra)})
		if res := load(t, Root{dir, SourceProject}); !res.OK() {
			t.Errorf("%s: %v", name, res.Issues)
		}
	}
	invalid := []struct{ name, extra, field string }{
		{"unknown mode", "memory:\n  mode: private\n", "memory.mode"},
		{"no mode", "memory:\n  read_from: [shared]\n", "memory"},
		{"reserved namespace", "memory:\n  mode: isolated\n  namespace: shared\n", "memory.namespace"},
		{"namespace without isolated", "memory:\n  mode: shared\n  namespace: moon-ui\n", "memory.mode"},
		{"bad read_from", "memory:\n  mode: isolated\n  read_from: [\"a b\"]\n", "memory.read_from.0"},
		{"zero retention", "memory:\n  mode: isolated\n  retention_days: 0\n", "memory.retention_days"},
		{"server name taken", "memory:\n  mode: isolated\ntools:\n  mcp:\n    - server: basalto\n      command: x\n", "tools.mcp.0.server"},
	}
	for _, c := range invalid {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, map[string]string{"moons/a/moon.yaml": moon("moon-a", c.extra)})
			res := load(t, Root{dir, SourceProject})
			if res.OK() || !hasIssue(res, c.field, "") {
				t.Errorf("want an issue on %s: %v", c.field, res.Issues)
			}
		})
	}
	// Without memory, a server called basalto is just a server.
	dir := t.TempDir()
	write(t, dir, map[string]string{"moons/a/moon.yaml": moon("moon-a", "tools:\n  mcp:\n    - server: basalto\n      command: x\n")})
	if res := load(t, Root{dir, SourceProject}); !res.OK() {
		t.Errorf("basalto server without memory: %v", res.Issues)
	}
}

func TestMemoryServerArgs(t *testing.T) {
	cases := []struct {
		name string
		mem  *Memory
		args string // "" = no server
	}{
		{"omitted", nil, ""},
		{"off", &Memory{Mode: "off"}, ""},
		{"isolated", &Memory{Mode: "isolated"}, "mcp --write moon:ui --read moon:ui"},
		{"isolated read_from", &Memory{Mode: "isolated", ReadFrom: []string{"shared", "moon:ops"}}, "mcp --write moon:ui --read moon:ui,shared,moon:ops"},
		{"custom namespace", &Memory{Mode: "isolated", Namespace: "moon-ui", ReadFrom: []string{"moon-ui"}}, "mcp --write moon-ui --read moon-ui"},
		{"shared", &Memory{Mode: "shared"}, "mcp --write shared --read shared"},
		{"shared read_from", &Memory{Mode: "shared", ReadFrom: []string{"moon:ops", "moon:ops"}}, "mcp --write shared --read shared,moon:ops"},
	}
	for _, c := range cases {
		srv, ok := Moon{Name: "ui", Memory: c.mem}.MemoryServer()
		if c.args == "" {
			if ok {
				t.Errorf("%s: server started: %+v", c.name, srv)
			}
			continue
		}
		if !ok || srv.Server != MemoryServerName || srv.Command != "basalto" || strings.Join(srv.Args, " ") != c.args {
			t.Errorf("%s: %v %+v", c.name, ok, srv)
		}
		if len(srv.Allow) != 0 || !reflect.DeepEqual(srv.Env, map[string]string(nil)) {
			t.Errorf("%s: unexpected allow/env: %+v", c.name, srv)
		}
	}
}
