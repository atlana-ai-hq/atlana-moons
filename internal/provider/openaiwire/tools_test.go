package openaiwire

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/mcpclient"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/httpapi"
)

type fakeMCP struct {
	calls  []string
	closed bool
}

func (f *fakeMCP) Tools(context.Context) ([]mcpclient.Tool, error) {
	return []mcpclient.Tool{
		{Name: "search", Description: "find", InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Name: "read", Description: "read"},
	}, nil
}
func (f *fakeMCP) Call(_ context.Context, name string, args json.RawMessage) (string, error) {
	f.calls = append(f.calls, name+" "+string(args))
	return "[3:1] we picked teal", nil
}
func (f *fakeMCP) Close() { f.closed = true }

func client() *httpapi.Client {
	return &httpapi.Client{Sleep: func(context.Context, time.Duration) error { return nil }, Backoff: []time.Duration{}, Classify: Classify}
}

func drain(ch <-chan provider.Event) (text string, usage *provider.Usage, perr *provider.Error) {
	for e := range ch {
		switch e.Kind {
		case provider.EventTextDelta:
			text += e.Text
		case provider.EventUsage:
			usage = e.Usage
		case provider.EventError:
			perr = e.Err
		}
	}
	return
}

func TestStreamWithToolsLoop(t *testing.T) {
	fm := &fakeMCP{}
	old := startMCP
	defer func() { startMCP = old }()
	startMCP = func(context.Context, provider.MCPServer, string) (mcpServer, error) { return fm, nil }
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		msg := map[string]any{"role": "assistant", "content": "teal"}
		if len(bodies) == 1 {
			msg = map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{
				"id": "c1", "type": "function", "function": map[string]any{"name": "basalto__search", "arguments": `{"query":"colour"}`}}}}
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}, "usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 5}})
	}))
	defer srv.Close()
	c := Call{Client: client(), URL: srv.URL, Name: "local", Model: "qwen3:8b"}
	ch, err := c.StreamWithTools(context.Background(), provider.Request{
		System: "sys", Messages: []provider.Message{{Role: "user", Text: "which colour?"}},
		MCP:          []provider.MCPServer{{Name: "basalto", Command: "basalto"}},
		AllowedTools: []string{"mcp__basalto__search"},
	})
	if err != nil {
		t.Fatal(err)
	}
	text, usage, perr := drain(ch)
	if perr != nil || text != "teal" || usage == nil || usage.In != 200 || usage.Out != 10 {
		t.Fatalf("text=%q usage=%+v err=%v", text, usage, perr)
	}
	if len(fm.calls) != 1 || fm.calls[0] != `search {"query":"colour"}` || !fm.closed {
		t.Errorf("calls=%v closed=%v", fm.calls, fm.closed)
	}
	tools := bodies[0]["tools"].([]any)
	if len(tools) != 1 || !strings.Contains(mustJSON(tools), `"name":"basalto__search"`) {
		t.Errorf("only allowed tools are offered: %s", mustJSON(tools))
	}
	msgs := bodies[1]["messages"].([]any)
	last := msgs[len(msgs)-1].(map[string]any)
	if last["role"] != "tool" || last["tool_call_id"] != "c1" || last["content"] != "[3:1] we picked teal" {
		t.Errorf("tool result: %v", last)
	}
}

func TestStreamWithToolsUnsupported(t *testing.T) {
	old := startMCP
	defer func() { startMCP = old }()
	startMCP = func(context.Context, provider.MCPServer, string) (mcpServer, error) { return &fakeMCP{}, nil }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":{"message":"registry.ollama.ai/library/gemma:2b does not support tools"}}`))
	}))
	defer srv.Close()
	c := Call{Client: client(), URL: srv.URL, Name: "local", Model: "gemma:2b"}
	ch, err := c.StreamWithTools(context.Background(), provider.Request{Messages: []provider.Message{{Role: "user", Text: "hi"}}, MCP: []provider.MCPServer{{Name: "basalto"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, perr := drain(ch); perr == nil || perr.Code != provider.CodeToolsUnsupported {
		t.Fatalf("want tools_unsupported, got %+v", perr)
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
