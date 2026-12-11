package mcpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// The test binary doubles as a fake MCP server when FAKE_MCP is set.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_MCP") != "" {
		fakeServer()
		return
	}
	os.Exit(m.Run())
}

func fakeServer() {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var r struct {
			ID     *int
			Method string
			Params struct {
				Name      string
				Arguments map[string]any
			}
		}
		json.Unmarshal(sc.Bytes(), &r)
		if r.ID == nil {
			continue
		}
		var result any
		switch r.Method {
		case "initialize":
			fmt.Println(`{"jsonrpc":"2.0","method":"notifications/message","params":{}}`) // skipped by the client
			result = map[string]any{"protocolVersion": "2025-06-18", "serverInfo": map[string]any{"name": "fake"}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "search", "description": "find", "inputSchema": map[string]any{"type": "object"}}}}
		case "tools/call":
			if r.Params.Name == "where" {
				wd, _ := os.Getwd()
				result = map[string]any{"content": []any{map[string]any{"type": "text", "text": wd}}}
				break
			}
			if r.Params.Name == "boom" {
				result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "bad query"}}, "isError": true}
				break
			}
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "found " + fmt.Sprint(r.Params.Arguments["query"]) + " in " + os.Getenv("BASALTO_DB")}}}
		}
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": *r.ID, "result": result})
		fmt.Println(string(b))
	}
}

func TestClient(t *testing.T) {
	exe, _ := os.Executable()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Start(ctx, provider.MCPServer{Command: exe, Env: map[string]string{"FAKE_MCP": "1", "BASALTO_DB": "/x.db"}}, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	tools, err := c.Tools(ctx)
	if err != nil || len(tools) != 1 || tools[0].Name != "search" || !strings.Contains(string(tools[0].InputSchema), "object") {
		t.Fatalf("%+v %v", tools, err)
	}
	out, err := c.Call(ctx, "search", json.RawMessage(`{"query":"teal"}`))
	if err != nil || out != "found teal in /x.db" {
		t.Fatalf("%q %v", out, err)
	}
	if out, _ := c.Call(ctx, "where", nil); out != dir {
		t.Errorf("server runs in %q, want %q", out, dir)
	}
	if out, _ := c.Call(ctx, "boom", nil); out != "error: bad query" {
		t.Errorf("tool error: %q", out)
	}
}

func TestStartFailsForMissingCommand(t *testing.T) {
	if _, err := Start(context.Background(), provider.MCPServer{Command: "/nonexistent/basalto"}, ""); err == nil {
		t.Fatal("want error")
	}
}
