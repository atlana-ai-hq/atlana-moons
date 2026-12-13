// Package orchmcp gives the orchestrator its tools (US-42).
//
// It works like permmcp: the model's CLI starts `moons orchestrator-mcp
// --socket <path>`, which runs Serve, a minimal MCP server over stdio.
// Each tool call goes over a unix socket to the running moons, which
// answers it: list_templates at once, propose_plan once the user answered
// the plan. Only the orchestrator's turns get this server.
//
// The socket lives in a private 0700 folder made for the run, so only the
// user's own processes can reach it.
package orchmcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Server is the MCP server's name in the model's config.
const Server = "moons_orchestrator"

// Tools.
const (
	ToolListTemplates = "list_templates"
	ToolProposePlan   = "propose_plan"
)

// MaxSteps is the most steps a plan may have.
const MaxSteps = 30

// maxRequest bounds one request read from the socket.
const maxRequest = 1 << 20

// Request is one tool call sent over the socket.
type Request struct {
	Tool  string          `json:"tool"`
	Input json.RawMessage `json:"input"`
}

// Result is a tool call's result: JSON text, or an error the model reads.
type Result struct {
	Text    string `json:"text"`
	IsError bool   `json:"is_error,omitempty"`
}

// JSON is a result holding v as JSON.
func JSON(v any) Result {
	b, err := json.Marshal(v)
	if err != nil {
		return Errorf("internal", "%v", err)
	}
	return Result{Text: string(b)}
}

// Errorf is an error result `{"error": code, "message": …}`.
func Errorf(code, format string, args ...any) Result {
	b, _ := json.Marshal(map[string]string{"error": code, "message": fmt.Sprintf(format, args...)})
	return Result{Text: string(b), IsError: true}
}

// Allowed are the tool names the model may call without asking.
func Allowed() []string {
	return []string{"mcp__" + Server + "__" + ToolListTemplates, "mcp__" + Server + "__" + ToolProposePlan}
}

// Servers is the MCP server entry that runs cmd (`moons orchestrator-mcp`)
// on socket.
func Servers(cmd []string, socket string) []provider.MCPServer {
	if len(cmd) == 0 {
		return nil
	}
	args := append(append([]string(nil), cmd[1:]...), "--socket", socket)
	return []provider.MCPServer{{Name: Server, Command: cmd[0], Args: args}}
}

// Brief tells the orchestrator's model how it works; it goes into the
// system prompt of each turn that has the tools.
const Brief = `

## You are the orchestrator
The user gives you a goal in any form: text, a file, a Notion page, an Atlana plan. Read what you need with your own tools.
Then split the goal into tasks for the other moons:
1. Call list_templates to see which moons can do the work.
2. Call propose_plan with numbered steps, in the order they should run: for each step a short title, the template (a moon's name) and the prompt that moon will get.
The user approves, edits or rejects the plan. On "edit", the steps in the result are the user's: use them. On "no", read the note and propose again, or ask the user.
You don't change files yourself.
`

// Forward sends one request over the socket and waits for its result,
// however long the user takes. Any failure is an error result.
func Forward(socket string, r Request) Result {
	c, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return Errorf("unavailable", "moons couldn't take the call: %v", err)
	}
	defer c.Close()
	if err := json.NewEncoder(c).Encode(r); err != nil {
		return Errorf("unavailable", "moons couldn't take the call: %v", err)
	}
	var res Result
	if err := json.NewDecoder(c).Decode(&res); err != nil {
		return Errorf("unavailable", "no answer from moons: %v", err)
	}
	return res
}

// Handler answers one tool call. ctx ends when the caller went away (the
// turn was cancelled) or the listener closed.
type Handler func(ctx context.Context, r Request) Result

// Listener takes tool calls on a private socket.
type Listener struct {
	dir, socket string
	ln          net.Listener
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
}

// Listen makes a 0700 folder in tempDir ("" is the system's) with the
// socket in it, and answers each call with h.
func Listen(tempDir string, h Handler) (*Listener, error) {
	dir, err := os.MkdirTemp(tempDir, "moons-orch-")
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	l := &Listener{dir: dir, socket: filepath.Join(dir, "s")}
	if l.ln, err = net.Listen("unix", l.socket); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	l.ctx, l.cancel = context.WithCancel(context.Background())
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		for {
			c, err := l.ln.Accept()
			if err != nil {
				return // closed
			}
			l.wg.Add(1)
			go func() {
				defer l.wg.Done()
				l.handle(c, h)
			}()
		}
	}()
	return l, nil
}

// Socket is the socket's path.
func (l *Listener) Socket() string { return l.socket }

// Close stops taking calls, ends the ones waiting and removes the folder.
func (l *Listener) Close() error {
	l.cancel()
	err := l.ln.Close()
	l.wg.Wait()
	_ = os.RemoveAll(l.dir)
	return err
}

func (l *Listener) handle(c net.Conn, h Handler) {
	defer c.Close()
	var r Request
	dec := json.NewDecoder(io.LimitReader(c, maxRequest))
	if err := dec.Decode(&r); err != nil {
		return
	}
	ctx, cancel := context.WithCancel(l.ctx)
	defer cancel()
	go func() { // the caller hangs up: the turn was cancelled
		var b [1]byte
		_, _ = c.Read(b[:])
		cancel()
	}()
	res := h(ctx, r)
	_ = json.NewEncoder(c).Encode(res)
}

// rpc and reply are JSON-RPC 2.0 messages.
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
// until in ends. call answers each tool call (Forward on the socket, in the
// real command). Calls run one at a time, as the model makes them.
func Serve(in io.Reader, out io.Writer, call func(Request) Result) error {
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
				"serverInfo":      map[string]any{"name": "moons-orchestrator", "version": "1"},
			}
		case "ping":
			r.Result = map[string]any{}
		case "tools/list":
			r.Result = map[string]any{"tools": toolList}
		case "tools/call":
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(m.Params, &p)
			res := Errorf("unknown_tool", "unknown tool %q", p.Name)
			if p.Name == ToolListTemplates || p.Name == ToolProposePlan {
				in := p.Arguments
				if len(in) == 0 {
					in = json.RawMessage("{}")
				}
				res = call(Request{Tool: p.Name, Input: in})
			}
			r.Result = map[string]any{"content": []any{map[string]any{"type": "text", "text": res.Text}}, "isError": res.IsError}
		default:
			r.Error = &rpcError{Code: -32601, Message: "method not found: " + m.Method}
		}
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return sc.Err()
}

var toolList = []any{
	map[string]any{
		"name":        ToolListTemplates,
		"description": "Lists the moons a plan step can use as its template: name, role, access (what it may change), provider and purpose.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	},
	map[string]any{
		"name": ToolProposePlan,
		"description": "Proposes a plan for the user's goal: numbered steps, run in order, each a task for one moon. Blocks until the user answers. " +
			`Returns {"goal_id","answer":"yes|no|edit","steps":[…],"note"}: on yes or edit the plan is stored as a goal with these steps; on no nothing is stored and the note says why.`,
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"steps": map[string]any{
					"type": "array", "minItems": 1, "maxItems": MaxSteps,
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"title":    map[string]any{"type": "string", "description": "a few words"},
							"template": map[string]any{"type": "string", "description": "the moon that does the step (from list_templates)"},
							"prompt":   map[string]any{"type": "string", "description": "what that moon is asked to do"},
						},
						"required": []string{"title", "template", "prompt"},
					},
				},
			},
			"required": []string{"steps"},
		},
	},
}
