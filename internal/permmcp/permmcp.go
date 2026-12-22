// Package permmcp lets the user approve a moon's tool calls in the TUI.
//
// `claude -p` can't ask the user itself. With --permission-prompt-tool it
// calls an MCP tool instead, for every tool call that isn't pre-allowed.
// This package is that MCP tool: `moons permission-mcp --socket <path>`
// runs Serve, a minimal MCP server over stdio with one tool, approve. Each
// call is forwarded over a unix socket to the running moons, which shows
// it in the TUI and sends back the answer.
//
// The socket lives in a private 0700 folder made for one call, so only
// the user's own processes can reach it.
package permmcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"time"
)

// Tool is the MCP tool name; claude sees it as mcp__<server>__approve.
const Tool = "approve"

// Request is what the MCP server sends over the socket.
type Request struct {
	Tool  string          `json:"tool"`
	Input json.RawMessage `json:"input"`
}

// Answer is the user's decision.
type Answer struct {
	Allow   bool   `json:"allow"`
	Message string `json:"message,omitempty"`
}

// Ask sends one request over the socket and waits for the answer. Any
// failure denies: a tool never runs because the question couldn't be asked.
func Ask(socket string, r Request) Answer {
	c, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return Answer{Message: "moons couldn't ask the user: " + err.Error()}
	}
	defer c.Close()
	if err := json.NewEncoder(c).Encode(r); err != nil {
		return Answer{Message: "moons couldn't ask the user: " + err.Error()}
	}
	var a Answer
	if err := json.NewDecoder(c).Decode(&a); err != nil {
		return Answer{Message: "no answer from the user: " + err.Error()}
	}
	return a
}

type rpc struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type reply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve runs the MCP server on in/out (newline-delimited JSON-RPC 2.0)
// until in ends. ask answers each approve call (Ask on the socket, in the
// real command).
func Serve(in io.Reader, out io.Writer, ask func(Request) Answer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		var m rpc
		if json.Unmarshal(sc.Bytes(), &m) != nil || len(m.ID) == 0 {
			continue // notifications and junk get no reply
		}
		r := reply{JSONRPC: "2.0", ID: m.ID}
		switch m.Method {
		case "initialize":
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if p.ProtocolVersion == "" {
				p.ProtocolVersion = "2025-06-18"
			}
			r.Result = map[string]any{
				"protocolVersion": p.ProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "moons", "version": "1"},
			}
		case "ping":
			r.Result = map[string]any{}
		case "tools/list":
			r.Result = map[string]any{"tools": []any{map[string]any{
				"name":        Tool,
				"description": "Asks the moons user to allow or deny a tool call. Used by moons for permission prompts; never call it yourself.",
				"inputSchema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"tool_name":   map[string]any{"type": "string"},
						"input":       map[string]any{"type": "object"},
						"tool_use_id": map[string]any{"type": "string"},
					},
					"required": []string{"tool_name"},
				},
			}}}
		case "tools/call":
			r.Result = call(m.Params, ask)
		default:
			r.Error = &rpcError{Code: -32601, Message: "method not found: " + m.Method}
		}
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return sc.Err()
}

// Denied is what the model is told when a person denies a call without a
// reason. The call never runs either way; the text only says what to do next,
// because a bare "denied" left moons stopping a task they could still finish
// with the tools they were allowed (benchmarks/README.md, 2026-12-22 runs).
// Other tools are asked as before, so this widens nothing.
const Denied = "The user denied this tool call, so it did not run; don't make it again. " +
	"If you can still finish the task with the tools you're allowed to use, go on: " +
	"for example, change a file with your edit tool instead of a shell command. " +
	"Otherwise stop and say what you need."

// call answers tools/call in the shape claude's permission prompt tool
// expects: a text block with {"behavior":"allow","updatedInput":…} or
// {"behavior":"deny","message":…}.
func call(params json.RawMessage, ask func(Request) Answer) any {
	var p struct {
		Name      string `json:"name"`
		Arguments struct {
			ToolName string          `json:"tool_name"`
			Input    json.RawMessage `json:"input"`
		} `json:"arguments"`
	}
	_ = json.Unmarshal(params, &p)
	var decision any
	switch {
	case p.Name != Tool:
		decision = map[string]any{"behavior": "deny", "message": fmt.Sprintf("unknown tool %q", p.Name)}
	default:
		input := p.Arguments.Input
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		a := ask(Request{Tool: p.Arguments.ToolName, Input: input})
		if a.Allow {
			decision = map[string]any{"behavior": "allow", "updatedInput": input}
		} else {
			msg := a.Message
			if msg == "" {
				msg = Denied
			}
			decision = map[string]any{"behavior": "deny", "message": msg}
		}
	}
	text, _ := json.Marshal(decision)
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": string(text)}}}
}
