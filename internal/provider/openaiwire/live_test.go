package openaiwire

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// TestLiveOllamaTools runs a real local model against a real basalto:
// MOONS_LIVE_OLLAMA=qwen3:8b BASALTO_DB=/path/to.db go test -run Live ./internal/provider/openaiwire
func TestLiveOllamaTools(t *testing.T) {
	model := os.Getenv("MOONS_LIVE_OLLAMA")
	if model == "" {
		t.Skip("set MOONS_LIVE_OLLAMA to a local model with tool calling")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c := Call{Client: client(), URL: "http://127.0.0.1:11434/v1/chat/completions", Name: "local", Model: model}
	ch, err := c.StreamWithTools(ctx, provider.Request{
		System:   "Answer from the recorded history of my past coding sessions, using the basalto tools. Reply in one sentence.",
		Messages: []provider.Message{{Role: "user", Text: "Which repository was missing when a release step tried to publish the Homebrew formula?"}},
		MCP:      []provider.MCPServer{{Name: "basalto", Command: "basalto", Args: []string{"mcp", "--write", "shared", "--read", "shared"}, Env: map[string]string{"BASALTO_DB": os.Getenv("BASALTO_DB")}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	text, usage, perr := drain(ch)
	t.Logf("reply %q usage %+v", text, usage)
	if perr != nil || !strings.Contains(strings.NewReplacer("«", "", "»", "").Replace(text), "homebrew-tap") {
		t.Fatalf("err=%v", perr)
	}
}
