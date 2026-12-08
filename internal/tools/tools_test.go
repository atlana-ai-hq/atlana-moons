package tools

import (
	"reflect"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

func TestBuild(t *testing.T) {
	tests := []struct {
		name    string
		mcp     []moonspec.MCPServer
		servers []string
		allowed []string
	}{
		{name: "no tools"},
		{
			name:    "allow list",
			mcp:     []moonspec.MCPServer{{Server: "atlana", Command: "station", Args: []string{"mcp"}, Allow: []string{"validate", "status"}}},
			servers: []string{"atlana"},
			allowed: []string{"mcp__atlana__validate", "mcp__atlana__status"},
		},
		{
			name:    "empty allow means every tool",
			mcp:     []moonspec.MCPServer{{Server: "atlana", Command: "station"}},
			servers: []string{"atlana"},
			allowed: []string{"mcp__atlana"},
		},
		{
			name: "only listed servers, in order",
			mcp: []moonspec.MCPServer{
				{Server: "atlana", Command: "station", Allow: []string{"doctor"}},
				{Server: "docs", Command: "docs-mcp"},
			},
			servers: []string{"atlana", "docs"},
			allowed: []string{"mcp__atlana__doctor", "mcp__docs"},
		},
		{
			name: "duplicates merge",
			mcp: []moonspec.MCPServer{
				{Server: "atlana", Command: "station", Allow: []string{"doctor"}},
				{Server: "atlana", Command: "station", Allow: []string{"doctor", "scan"}},
			},
			servers: []string{"atlana"},
			allowed: []string{"mcp__atlana__doctor", "mcp__atlana__scan"},
		},
		{
			name: "an empty allow wins over a list",
			mcp: []moonspec.MCPServer{
				{Server: "atlana", Command: "station", Allow: []string{"doctor"}},
				{Server: "atlana", Command: "station"},
			},
			servers: []string{"atlana"},
			allowed: []string{"mcp__atlana"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := Build(moonspec.Moon{Tools: moonspec.Tools{MCP: tt.mcp}})
			var names []string
			for _, srv := range s.Servers {
				names = append(names, srv.Name)
			}
			if !reflect.DeepEqual(names, tt.servers) {
				t.Errorf("servers = %v, want %v", names, tt.servers)
			}
			if !reflect.DeepEqual(s.Allowed, tt.allowed) {
				t.Errorf("allowed = %v, want %v", s.Allowed, tt.allowed)
			}
		})
	}
}

func TestBuildCopiesServer(t *testing.T) {
	spec := moonspec.Moon{Tools: moonspec.Tools{MCP: []moonspec.MCPServer{{
		Server: "atlana", Command: "station", Args: []string{"mcp"}, Env: map[string]string{"A": "1"},
	}}}}
	s := Build(spec)
	want := provider.MCPServer{Name: "atlana", Command: "station", Args: []string{"mcp"}, Env: map[string]string{"A": "1"}}
	if !reflect.DeepEqual(s.Servers[0], want) {
		t.Fatalf("server = %+v, want %+v", s.Servers[0], want)
	}
	s.Servers[0].Args[0] = "changed"
	s.Servers[0].Env["A"] = "2"
	if spec.Tools.MCP[0].Args[0] != "mcp" || spec.Tools.MCP[0].Env["A"] != "1" {
		t.Fatal("Build must not share slices or maps with the spec")
	}
}
