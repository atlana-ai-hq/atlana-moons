// Package mcpclient runs an MCP server over stdio for a driver whose model
// calls tools through its own API (basalto US-13: local models through
// OpenAI-compatible tool calling). It speaks the newline-delimited JSON-RPC
// of the MCP stdio transport: initialize, tools/list and tools/call.
package mcpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Tool is one tool the server offers.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// Client is one running server.
type Client struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	mu   sync.Mutex
	next int
}

// Start runs the server in dir ("" is the app's folder) with its command, args
// and env, and initializes it.
func Start(ctx context.Context, srv provider.MCPServer, dir string) (*Client, error) {
	cmd := exec.Command(srv.Command, srv.Args...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	for k, v := range srv.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &Client{cmd: cmd, in: in, out: bufio.NewReaderSize(out, 64<<10)}
	if _, err := c.rpc(ctx, "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "moons", "version": "1"},
	}); err != nil {
		c.Close()
		return nil, err
	}
	if err := c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// Tools lists the server's tools.
func (c *Client) Tools(ctx context.Context) ([]Tool, error) {
	raw, err := c.rpc(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var r struct{ Tools []Tool }
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	return r.Tools, nil
}

// Call runs one tool and returns its text; a tool error is returned as text
// for the model (isError), not as an error.
func (c *Client) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	raw, err := c.rpc(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return "", err
	}
	var r struct {
		Content []struct{ Type, Text string }
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, p := range r.Content {
		if p.Type == "text" {
			b.WriteString(p.Text)
		}
	}
	if r.IsError {
		return "error: " + b.String(), nil
	}
	return b.String(), nil
}

// Close stops the server.
func (c *Client) Close() {
	c.in.Close()
	done := make(chan struct{})
	go func() { c.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		c.cmd.Process.Kill()
		<-done
	}
}

func (c *Client) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = c.in.Write(append(b, '\n'))
	return err
}

// rpc sends one request and reads lines until its response; notifications
// from the server are skipped.
func (c *Client) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next++
	id := c.next
	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	type reply struct {
		raw json.RawMessage
		err error
	}
	ch := make(chan reply, 1)
	go func() {
		for {
			line, err := c.out.ReadBytes('\n')
			if err != nil {
				ch <- reply{err: fmt.Errorf("mcp %s: %w", method, err)}
				return
			}
			var r struct {
				ID     *int            `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(line, &r) != nil || r.ID == nil || *r.ID != id {
				continue
			}
			if r.Error != nil {
				ch <- reply{err: errors.New("mcp " + method + ": " + r.Error.Message)}
				return
			}
			ch <- reply{raw: r.Result}
			return
		}
	}()
	select {
	case r := <-ch:
		return r.raw, r.err
	case <-ctx.Done():
		c.cmd.Process.Kill()
		return nil, ctx.Err()
	}
}
