package scripts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// MCPRequest describes an MCP server that asks to be started. Env carries
// only the variable names: values may be secrets.
type MCPRequest struct {
	Server  string   `json:"server"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	EnvKeys []string `json:"env_keys,omitempty"`
	// EnvShown holds the values of the env vars that change which program
	// runs or how (see ShowEnvValue); other values stay hidden.
	EnvShown map[string]string `json:"env_shown,omitempty"`
	Pack     string            `json:"pack,omitempty"`
}

// ShowEnvValue reports whether the approval prompt shows an env var's
// value: PATH, NODE_OPTIONS, LD_*, DYLD_* and PYTHON* pick or change the
// program that runs, so the user must see them. Other values may be
// secrets and stay hidden.
func ShowEnvValue(key string) bool {
	k := strings.ToUpper(key)
	return k == "PATH" || k == "NODE_OPTIONS" || strings.HasPrefix(k, "LD_") || strings.HasPrefix(k, "DYLD_") || strings.HasPrefix(k, "PYTHON")
}

// MCPDeclined is an MCP server left out of a turn, and why.
type MCPDeclined struct {
	Server string
	Note   string
}

// MCPGate decides which of a moon's MCP servers may start on a turn. A
// server's command, args, env, allow list and (for a vendored pack) the
// pack's mcp.json are hashed; a new or changed hash asks through the same
// Approver as scripts, an approved unchanged one doesn't ask again.
type MCPGate struct {
	Moon      string
	MoonDir   string // where packs/<pack>/mcp.json lives
	Approvals Approvals
	Approve   Approver // nil declines every unapproved server

	mu sync.Mutex
}

// MCPHash identifies an MCP server definition (after a pack was resolved)
// and, for a pack, the bytes of its mcp.json.
func MCPHash(srv moonspec.MCPServer, packJSON []byte) string {
	h := sha256.New()
	field := func(k, v string) { fmt.Fprintf(h, "%s=%d:%s\x00", k, len(v), v) }
	field("server", srv.Server)
	field("command", srv.Command)
	for _, a := range srv.Args {
		field("arg", a)
	}
	keys := make([]string, 0, len(srv.Env))
	for k := range srv.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		field("envk", k)
		field("envv", srv.Env[k])
	}
	for _, a := range srv.Allow {
		field("allow", a)
	}
	for _, t := range srv.ReadOnly { // none: the hash from before US-25
		field("read_only", t)
	}
	field("pack", srv.Pack)
	if srv.Pack != "" {
		field("mcp.json", string(packJSON))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func (g *MCPGate) packJSON(pack string) []byte {
	if pack == "" || g.MoonDir == "" || filepath.Base(pack) != pack {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(g.MoonDir, "packs", pack, "mcp.json"))
	if err != nil {
		return []byte("\x00unreadable")
	}
	return b
}

// Filter returns the servers that may start this turn, in order, and the
// ones left out. Each server name is decided once per call; a definition
// listed twice must be approved as a whole (every entry of that name).
func (g *MCPGate) Filter(ctx context.Context, servers []moonspec.MCPServer) ([]moonspec.MCPServer, []MCPDeclined) {
	if len(servers) == 0 {
		return nil, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	// One hash per server name, over every entry with that name.
	var order []string
	parts := map[string][]string{}
	first := map[string]moonspec.MCPServer{}
	envKeys := map[string][]string{}
	for _, s := range servers {
		if _, ok := parts[s.Server]; !ok {
			order = append(order, s.Server)
			first[s.Server] = s
		}
		parts[s.Server] = append(parts[s.Server], MCPHash(s, g.packJSON(s.Pack)))
		for k := range s.Env {
			if !slices.Contains(envKeys[s.Server], k) {
				envKeys[s.Server] = append(envKeys[s.Server], k)
			}
		}
	}
	var known map[string]string
	var loadErr error
	if g.Approvals != nil {
		known, loadErr = g.Approvals.LoadApprovals(g.Moon)
	}
	if known == nil {
		known = map[string]string{}
	}
	ok := map[string]bool{}
	var declined []MCPDeclined
	dirty := false
	for _, name := range order {
		hash := parts[name][0]
		if len(parts[name]) > 1 {
			sum := sha256.New()
			for _, p := range parts[name] {
				sum.Write([]byte(p))
			}
			hash = "sha256:" + hex.EncodeToString(sum.Sum(nil))
		}
		if loadErr != nil {
			declined = append(declined, MCPDeclined{Server: name, Note: "can't read approvals: " + loadErr.Error()})
			continue
		}
		prev, seen := known[name]
		if prev == hash {
			ok[name] = true
			continue
		}
		if g.Approve == nil {
			declined = append(declined, MCPDeclined{Server: name, Note: "not approved"})
			continue
		}
		if ctx.Err() != nil {
			declined = append(declined, MCPDeclined{Server: name, Note: "not approved"})
			continue
		}
		s := first[name]
		keys := envKeys[name]
		sort.Strings(keys)
		var shown map[string]string
		for k, v := range s.Env {
			if ShowEnvValue(k) {
				if shown == nil {
					shown = map[string]string{}
				}
				shown[k] = v
			}
		}
		yes, err := g.Approve(ctx, Request{
			Moon: g.Moon, Hash: hash, Changed: seen,
			MCP: &MCPRequest{Server: name, Command: s.Command, Args: slices.Clone(s.Args), EnvKeys: keys, EnvShown: shown, Pack: s.Pack},
		})
		switch {
		case err != nil:
			declined = append(declined, MCPDeclined{Server: name, Note: "approval failed: " + err.Error()})
		case !yes:
			declined = append(declined, MCPDeclined{Server: name, Note: "declined by the user"})
		default:
			ok[name] = true
			known[name] = hash
			dirty = true
		}
	}
	if dirty && g.Approvals != nil {
		_ = g.Approvals.SaveApprovals(g.Moon, known) // approved for this turn either way
	}
	var out []moonspec.MCPServer
	for _, s := range servers {
		if ok[s.Server] {
			out = append(out, s)
		}
	}
	return out, declined
}
