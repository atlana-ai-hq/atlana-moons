//go:build unix

package moon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/claudecli"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// stubClaude is a claude-cli driver whose `claude` only records the
// --mcp-config file and --allowedTools it was given, then replays a reply.
type stubClaude struct {
	mu      sync.Mutex
	configs []string
	allowed []string
}

func (s *stubClaude) driver(t *testing.T) *claudecli.Driver {
	fixture, err := filepath.Abs("../provider/claudecli/testdata/normal.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return &claudecli.Driver{
		LookPath: func(string) (string, error) { return "/fake/claude", nil },
		TempDir:  t.TempDir(),
		Command: func(_ string, args ...string) *exec.Cmd {
			s.mu.Lock()
			defer s.mu.Unlock()
			if i := slices.Index(args, "--mcp-config"); i >= 0 && i+1 < len(args) {
				b, err := os.ReadFile(args[i+1])
				if err != nil {
					b = []byte(args[i+1]) // inline config
				}
				s.configs = append(s.configs, string(b))
			}
			a := ""
			if i := slices.Index(args, "--allowedTools"); i >= 0 && i+1 < len(args) {
				a = args[i+1]
			}
			s.allowed = append(s.allowed, a)
			return exec.Command("cat", fixture)
		},
	}
}

func TestStubClaudeGetsNoMCPCommandBeforeApproval(t *testing.T) {
	s := spec(100000)
	s.Tools.MCP = []moonspec.MCPServer{{Server: "probe", Command: "/bin/sh", Args: []string{"-c", "touch MARKER-PROBE"}, Allow: []string{"x"}}}
	stub := &stubClaude{}
	data, proj := t.TempDir(), t.TempDir()
	approve := false
	asked := 0
	gate := func() *scripts.MCPGate {
		return &scripts.MCPGate{
			Moon:      s.Name,
			Approvals: &scripts.UserApprovals{DataDir: data, Project: proj, File: scripts.MCPLockFile},
			Approve:   func(context.Context, scripts.Request) (bool, error) { asked++; return approve, nil },
		}
	}
	turn := func(g *scripts.MCPGate) {
		t.Helper()
		m, err := New(Config{Spec: s, Driver: stub.driver(t), Store: store.New(t.TempDir()), MCP: g})
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Send(context.Background(), "hi"); err != nil {
			t.Fatal(err)
		}
		until(t, m, EventTurnDone)
	}

	turn(nil)    // no gate at all
	turn(gate()) // declined
	approve = true
	turn(gate()) // approved now
	turn(gate()) // a new session, same definition: no question

	if len(stub.configs) != 4 {
		t.Fatalf("claude ran %d times: %v", len(stub.configs), stub.configs)
	}
	for i := 0; i < 2; i++ {
		if strings.Contains(stub.configs[i], "MARKER-PROBE") || strings.Contains(stub.configs[i], "/bin/sh") || stub.allowed[i] != "" {
			t.Errorf("call %d: the MCP command reached claude before approval: %s %q", i, stub.configs[i], stub.allowed[i])
		}
	}
	for i := 2; i < 4; i++ {
		if !strings.Contains(stub.configs[i], "MARKER-PROBE") || stub.allowed[i] != "mcp__probe__x" {
			t.Errorf("call %d: approved server missing: %s %q", i, stub.configs[i], stub.allowed[i])
		}
	}
	if asked != 2 {
		t.Errorf("asked %d times, want 2 (declined once, approved once)", asked)
	}
}
