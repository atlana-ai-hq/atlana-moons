package openaiwire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mcpclient"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/tools"
)

// MaxToolRounds caps the tool calls of one turn (basalto US-13).
const MaxToolRounds = 6

// startMCP starts a request's MCP servers; a seam for tests.
var startMCP = func(ctx context.Context, srv provider.MCPServer, dir string) (mcpServer, error) {
	return mcpclient.Start(ctx, srv, dir)
}

type mcpServer interface {
	Tools(ctx context.Context) ([]mcpclient.Tool, error)
	Call(ctx context.Context, name string, args json.RawMessage) (string, error)
	Close()
}

type toolMsg struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"` // a JSON object, as a string
	} `json:"function"`
}

// StreamWithTools runs a turn whose model calls the request's MCP tools
// through the OpenAI-compatible API (tools and tool_calls), for local
// servers such as Ollama (basalto US-13). Each round is one non-streamed
// call; the tools of the approved servers run in between, at most
// MaxToolRounds times. The reply arrives whole. A server that rejects tools
// gives CodeToolsUnsupported, so the moon can fall back to recall.
func (c Call) StreamWithTools(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	if len(req.Messages) == 0 {
		return nil, &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.T("no messages to send")}
	}
	type route struct {
		srv  mcpServer
		tool string
	}
	routes := map[string]route{}
	var specs []map[string]any
	var servers []mcpServer
	closeAll := func() {
		for _, s := range servers {
			s.Close()
		}
	}
	for _, m := range req.MCP {
		s, err := startMCP(ctx, m, req.Dir)
		if err != nil {
			closeAll()
			return nil, &provider.Error{Code: provider.CodeUnavailable, Message: i18n.Sprintf("MCP server %s: %v", m.Name, err)}
		}
		servers = append(servers, s)
		ts, err := s.Tools(ctx)
		if err != nil {
			closeAll()
			return nil, &provider.Error{Code: provider.CodeUnavailable, Message: i18n.Sprintf("MCP server %s: %v", m.Name, err)}
		}
		prefix := tools.ServerName(m.Name)
		for _, t := range ts {
			if !allowedTool(req.AllowedTools, prefix, t.Name) {
				continue
			}
			name := m.Name + "__" + t.Name
			routes[name] = route{s, t.Name}
			params := t.InputSchema
			if len(params) == 0 {
				params = json.RawMessage(`{"type":"object"}`)
			}
			specs = append(specs, map[string]any{"type": "function", "function": map[string]any{
				"name": name, "description": t.Description, "parameters": params}})
		}
	}
	msgs := []toolMsg{}
	if req.System != "" {
		msgs = append(msgs, toolMsg{Role: "system", Content: req.System})
	}
	for _, m := range req.Messages {
		msgs = append(msgs, toolMsg{Role: m.Role, Content: m.Text})
	}
	model := req.Model
	if model == "" {
		model = c.Model
	}
	out := make(chan provider.Event, 16)
	go func() {
		defer close(out)
		defer closeAll()
		send := func(e provider.Event) {
			select {
			case out <- e:
			case <-ctx.Done():
			}
		}
		var total provider.Usage
		for round := 0; ; round++ {
			offer := specs
			if round == MaxToolRounds {
				offer = nil // last round: answer with what was found
			}
			reply, u, err := c.complete(ctx, model, req.MaxOutput, msgs, offer)
			total.In += u.In
			total.Out += u.Out
			total.Cached += u.Cached
			total.Estimated = total.Estimated || u.Estimated
			if err != nil {
				send(provider.Event{Kind: provider.EventError, Err: asProviderErr(err)})
				return
			}
			if len(reply.ToolCalls) == 0 {
				if reply.Content != "" {
					send(provider.Event{Kind: provider.EventTextDelta, Text: reply.Content})
				}
				send(provider.Event{Kind: provider.EventUsage, Usage: &total})
				send(provider.Event{Kind: provider.EventDone})
				return
			}
			msgs = append(msgs, toolMsg{Role: "assistant", Content: reply.Content, ToolCalls: reply.ToolCalls})
			for _, tc := range reply.ToolCalls {
				result := "error: unknown tool " + tc.Function.Name
				if r, ok := routes[tc.Function.Name]; ok {
					res, err := r.srv.Call(ctx, r.tool, json.RawMessage(tc.Function.Arguments))
					if err != nil {
						res = "error: " + err.Error()
					}
					result = res
				}
				msgs = append(msgs, toolMsg{Role: "tool", ToolCallID: tc.ID, Content: result})
			}
		}
	}()
	return out, nil
}

func allowedTool(allowed []string, prefix, tool string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, a := range allowed {
		if a == prefix || a == prefix+"__"+tool {
			return true
		}
	}
	return false
}

func asProviderErr(err error) *provider.Error {
	var pe *provider.Error
	if errors.As(err, &pe) {
		return pe
	}
	return &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
}

// complete is one non-streamed chat call with tools.
func (c Call) complete(ctx context.Context, model string, maxOut int, msgs []toolMsg, specs []map[string]any) (toolMsg, provider.Usage, error) {
	payload := map[string]any{"model": model, "messages": msgs, "stream": false}
	if maxOut > 0 {
		payload["max_tokens"] = maxOut
	}
	if len(specs) > 0 {
		payload["tools"] = specs
	}
	b, _ := json.Marshal(payload)
	key := c.Key
	resp, err := c.Client.Do(ctx, func(ctx context.Context) (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(b))
		if err == nil {
			if key != "" {
				r.Header.Set("Authorization", "Bearer "+key)
			}
			r.Header.Set("Content-Type", "application/json")
			for k, v := range c.Headers {
				r.Header.Set(k, v)
			}
		}
		return r, err
	})
	if err != nil {
		// Ollama: "<model> does not support tools"; others say similar.
		var pe *provider.Error
		if errors.As(err, &pe) && rejectsTools(pe.Message) {
			return toolMsg{}, provider.Usage{}, &provider.Error{Code: provider.CodeToolsUnsupported, Message: pe.Message}
		}
		return toolMsg{}, provider.Usage{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return toolMsg{}, provider.Usage{}, err
	}
	var r struct {
		Choices []struct {
			Message toolMsg `json:"message"`
		} `json:"choices"`
		Usage *struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
			Details    struct {
				Cached int `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || len(r.Choices) == 0 {
		return toolMsg{}, provider.Usage{}, &provider.Error{Code: provider.CodeStreamParse, Message: i18n.Sprintf("unexpected output from %s: %.120s", c.Name, raw)}
	}
	var u provider.Usage
	if r.Usage != nil {
		u = provider.Usage{In: r.Usage.Prompt, Out: r.Usage.Completion, Cached: r.Usage.Details.Cached}
	} else if c.NoUsage != nil {
		u = c.NoUsage(provider.Request{}, r.Choices[0].Message.Content)
	}
	return r.Choices[0].Message, u, nil
}

func rejectsTools(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "tool") && (strings.Contains(m, "not support") || strings.Contains(m, "unsupported"))
}
