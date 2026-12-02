// Package tools builds what a moon may use for one call from its moon.yaml:
// the MCP servers it lists and the tool names its allowlist permits. Servers
// that a moon doesn't list are never offered to it.
package tools

import (
	"maps"
	"slices"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Set is the per-call tool configuration of a moon.
type Set struct {
	Servers []provider.MCPServer
	// Allowed are the provider tool names that may run without asking:
	// "mcp__<server>__<tool>" for each allowed tool, or "mcp__<server>"
	// (every tool of that server) when its allow list is empty.
	Allowed []string
}

// ToolName is the name Claude gives a tool of an MCP server.
func ToolName(server, tool string) string { return "mcp__" + server + "__" + tool }

// ServerName is the name that allows every tool of an MCP server.
func ServerName(server string) string { return "mcp__" + server }

// Build returns the servers and allowed tools of m, in file order. A server
// listed twice is kept once; its allow lists are merged, and an empty one wins.
func Build(m moonspec.Moon) Set {
	var s Set
	idx := map[string]int{}
	all := map[string]bool{}
	allow := map[string][]string{}
	for _, srv := range m.Tools.MCP {
		if _, seen := idx[srv.Server]; !seen {
			idx[srv.Server] = len(s.Servers)
			s.Servers = append(s.Servers, provider.MCPServer{
				Name:    srv.Server,
				Command: srv.Command,
				Args:    slices.Clone(srv.Args),
				Env:     maps.Clone(srv.Env),
			})
		}
		if len(srv.Allow) == 0 {
			all[srv.Server] = true
		}
		allow[srv.Server] = append(allow[srv.Server], srv.Allow...)
	}
	for _, srv := range s.Servers {
		if all[srv.Name] {
			s.Allowed = append(s.Allowed, ServerName(srv.Name))
			continue
		}
		seen := map[string]bool{}
		for _, t := range allow[srv.Name] {
			if !seen[t] {
				seen[t] = true
				s.Allowed = append(s.Allowed, ToolName(srv.Name, t))
			}
		}
	}
	return s
}
