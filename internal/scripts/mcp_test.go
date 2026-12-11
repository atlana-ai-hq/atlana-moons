package scripts

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

func TestMCPGateAsksOncePerDefinition(t *testing.T) {
	proj, data, moonDir := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(moonDir, "packs", "kit"), 0o700); err != nil {
		t.Fatal(err)
	}
	packJSON := filepath.Join(moonDir, "packs", "kit", "mcp.json")
	if err := os.WriteFile(packJSON, []byte(`{"mcpServers":{"kit":{"command":"kit-mcp"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var asked []Request
	newGate := func() *MCPGate {
		return &MCPGate{
			Moon: "m", MoonDir: moonDir,
			Approvals: &UserApprovals{DataDir: data, Project: proj, File: MCPLockFile},
			Approve:   func(_ context.Context, r Request) (bool, error) { asked = append(asked, r); return true, nil },
		}
	}
	servers := []moonspec.MCPServer{
		{Server: "fs", Command: "fs-mcp", Args: []string{"--root", "."}, Env: map[string]string{"TOKEN": "s3cret"}},
		{Server: "kit", Command: "kit-mcp", Pack: "kit"},
	}
	ctx := context.Background()
	steps := []struct {
		name    string
		change  func()
		want    int  // requests made by this step
		changed bool // the last request says "changed"
	}{
		{"first turn asks for each", func() {}, 2, false},
		{"unchanged asks nothing", func() {}, 0, false},
		{"next session, unchanged", func() {}, 0, false},
		{"changed args ask again", func() { servers[0].Args = []string{"--root", "/"} }, 1, true},
		{"changed env asks again", func() { servers[0].Env["TOKEN"] = "other" }, 1, true},
		{"changed pack mcp.json asks again", func() {
			_ = os.WriteFile(packJSON, []byte(`{"mcpServers":{"kit":{"command":"kit-mcp","args":["x"]}}}`), 0o600)
		}, 1, true},
	}
	for _, s := range steps {
		s.change()
		before := len(asked)
		got, declined := newGate().Filter(ctx, servers)
		if len(got) != 2 || len(declined) != 0 {
			t.Fatalf("%s: got %v declined %v", s.name, got, declined)
		}
		if n := len(asked) - before; n != s.want {
			t.Fatalf("%s: asked %d, want %d", s.name, n, s.want)
		}
		if s.want > 0 && asked[len(asked)-1].Changed != s.changed {
			t.Errorf("%s: changed = %v", s.name, asked[len(asked)-1].Changed)
		}
	}
	r := asked[0]
	if r.MCP == nil || r.MCP.Command != "fs-mcp" || len(r.MCP.EnvKeys) != 1 || r.MCP.EnvKeys[0] != "TOKEN" {
		t.Errorf("request %+v", r.MCP)
	}
	// Removing or reinstalling the moon forgets MCP approvals too.
	if err := ClearApprovals(data, "m"); err != nil {
		t.Fatal(err)
	}
	before := len(asked)
	newGate().Filter(ctx, servers)
	if len(asked)-before != 2 {
		t.Errorf("after ClearApprovals asked %d, want 2", len(asked)-before)
	}
}

func TestMCPGateDeclines(t *testing.T) {
	servers := []moonspec.MCPServer{{Server: "a", Command: "a"}, {Server: "b", Command: "b"}}
	g := &MCPGate{Moon: "m", Approve: func(_ context.Context, r Request) (bool, error) { return r.MCP.Server == "a", nil }}
	got, declined := g.Filter(context.Background(), servers)
	if len(got) != 1 || got[0].Server != "a" || len(declined) != 1 || declined[0].Server != "b" {
		t.Fatalf("got %v declined %v", got, declined)
	}
	g = &MCPGate{Moon: "m"} // no approver: nothing starts
	if got, declined := g.Filter(context.Background(), servers); len(got) != 0 || len(declined) != 2 {
		t.Fatalf("got %v declined %v", got, declined)
	}
}

func TestMCPApprovalsDontApproveScripts(t *testing.T) {
	proj, data := t.TempDir(), t.TempDir()
	mcp := &UserApprovals{DataDir: data, Project: proj, File: MCPLockFile}
	if err := mcp.SaveApprovals("m", map[string]string{"x": "sha256:1"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(data, "approvals", ProjectKey(proj), "m", MCPLockFile))
	if err := os.WriteFile(filepath.Join(data, "approvals", ProjectKey(proj), "m", LockFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	got, _ := (&UserApprovals{DataDir: data, Project: proj}).LoadApprovals("m")
	if len(got) != 0 {
		t.Errorf("an MCP record approved a script: %v", got)
	}
}

func TestShowEnvValue(t *testing.T) {
	for k, want := range map[string]bool{
		"PATH": true, "NODE_OPTIONS": true, "LD_PRELOAD": true, "DYLD_INSERT_LIBRARIES": true,
		"PYTHONPATH": true, "PYTHONSTARTUP": true, "TOKEN": false, "API_KEY": false, "HOME": false,
	} {
		if got := ShowEnvValue(k); got != want {
			t.Errorf("ShowEnvValue(%q) = %v", k, got)
		}
	}
}

// Marking tools read_only asks again; a server without marks keeps the hash
// it was approved with before US-25.
func TestMCPHashReadOnly(t *testing.T) {
	a := moonspec.MCPServer{Server: "s", Command: "c", Allow: []string{"get"}}
	b := a
	b.ReadOnly = []string{"get"}
	if MCPHash(a, nil) == MCPHash(b, nil) {
		t.Error("the mark isn't in the hash")
	}
	if got := MCPHash(a, nil); got != "sha256:0a37de2df5f7a0c3cef9c0f7c132baf4a9fba90f9f2c1d06904c5b62b3ae6651" {
		t.Errorf("the hash of a server without marks changed: %s", got)
	}
}
