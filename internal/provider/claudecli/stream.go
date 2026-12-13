package claudecli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// KillGrace is how long a cancelled `claude` gets after SIGTERM before SIGKILL.
const KillGrace = 3 * time.Second

// Commander builds the command to run; tests replace it to replay fixtures.
type Commander func(name string, args ...string) *exec.Cmd

// emptyMCP is the MCP config of a moon without MCP servers.
const emptyMCP = `{"mcpServers":{}}`

// streamArgs builds the `claude -p` command line. The moon's context is sent
// on stdin. The user's own settings, hooks and MCP servers are not loaded: a
// moon sees only the servers in mcpConfig (a file path, or emptyMCP) and may
// run, without asking, only req.AllowedTools.
//
// Built-in file and shell tools stay off (`--tools ""`) unless the moon
// sets access (US-37), and `--dangerously-skip-permissions` is never used.
// dir is the absolute folder access applies to:
//   - read: Read, Grep and Glob, allowed only inside dir.
//   - ask: also Edit, Write and Bash, each one asked.
//   - write: Edit and Write allowed inside dir; Bash still asked.
//
// Read rules also cover Grep and Glob; Edit rules cover Write. A path rule
// that starts with // is absolute. claude runs some Bash commands unasked on
// its own (read-only ones like `ls`, and output redirected into a path an
// Edit rule allows), so a flag setting puts Bash on the ask list: every
// command is asked (checked live, claude 2.1.346).
//
// Approvals: with permTool set, a tool call outside --allowedTools goes to
// moons' permission MCP server (package permmcp), which asks the user in the
// TUI through a PermissionRequest event. Without it, claude denies the call
// on its own and the result's permission_denials become a warning.
func streamArgs(req provider.Request, mcpConfig, permTool, dir string) []string {
	tools, allowed, settings := "", append([]string(nil), req.AllowedTools...), ""
	if req.Access != "" {
		inDir := "(/" + filepath.ToSlash(dir) + "/**)"
		tools = "Read,Grep,Glob"
		allowed = append(allowed, "Read"+inDir)
		if req.Access != provider.AccessRead {
			tools += ",Edit,Write,Bash"
			settings = askBash
		}
		if req.Access == provider.AccessWrite {
			allowed = append(allowed, "Edit"+inDir, "Write"+inDir)
		}
	}
	args := []string{
		"-p",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--setting-sources", "",
		"--strict-mcp-config", "--mcp-config", mcpConfig,
		"--tools", tools,
	}
	if len(allowed) > 0 {
		args = append(args, "--allowedTools", strings.Join(allowed, ","))
	}
	if settings != "" {
		args = append(args, "--settings", settings)
	}
	if permTool != "" {
		args = append(args, "--permission-prompt-tool", permTool)
	}
	args = append(args, "--system-prompt", req.System)
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	return args
}

// askBash makes claude ask before every Bash command, even one it would
// otherwise run unasked.
const askBash = `{"permissions":{"ask":["Bash"]}}`

// mcpFile is the `--mcp-config` file format.
type mcpFile struct {
	Servers map[string]mcpEntry `json:"mcpServers"`
}

type mcpEntry struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env,omitempty"`
}

// writeMCPConfig writes the per-call MCP config to a new 0600 file in dir
// (the system temp dir when empty) and returns its path. The caller removes it.
func writeMCPConfig(dir string, servers []provider.MCPServer) (string, error) {
	cfg := mcpFile{Servers: map[string]mcpEntry{}}
	for _, s := range servers {
		args := s.Args
		if args == nil {
			args = []string{}
		}
		cfg.Servers[s.Name] = mcpEntry{Command: s.Command, Args: args, Env: s.Env}
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "moons-mcp-*.json") // CreateTemp uses 0600
	if err != nil {
		return "", err
	}
	if err := f.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return "", err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// prompt renders the conversation as one text prompt for `claude -p`.
func prompt(msgs []provider.Message) string {
	if len(msgs) == 1 {
		return msgs[0].Text
	}
	var b strings.Builder
	b.WriteString("<conversation>\n")
	for _, m := range msgs[:len(msgs)-1] {
		fmt.Fprintf(&b, "<%s>\n%s\n</%s>\n", m.Role, m.Text, m.Role)
	}
	b.WriteString("</conversation>\n\nReply to this latest message from the user:\n\n")
	b.WriteString(msgs[len(msgs)-1].Text)
	return b.String()
}

// Stream implements provider.Driver: it runs `claude -p` and maps its
// stream-json output to Events. Cancelling ctx stops the CLI and its children.
func (d *Driver) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	if len(req.Messages) == 0 {
		return nil, &provider.Error{Code: provider.CodeUnavailable, Message: "empty request"}
	}
	path, err := d.LookPath("claude")
	if err != nil {
		return nil, &provider.Error{Code: provider.CodeNotInstalled, Message: i18n.T("install Claude Code (https://claude.com/claude-code), or use an API key")}
	}
	command := d.Command
	if command == nil {
		command = exec.Command
	}
	out := make(chan provider.Event, 64)
	send := func(e provider.Event) {
		select {
		case out <- e:
		case <-ctx.Done():
		}
	}
	var dir string
	switch req.Access {
	case "":
	case provider.AccessRead, provider.AccessAsk, provider.AccessWrite:
		if dir, err = provider.AccessDir(req.Dir); err != nil {
			return nil, &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
		}
	default:
		return nil, &provider.Error{Code: provider.CodeAccessUnsupported, Message: i18n.Sprintf("unknown access %q", req.Access)}
	}
	servers, tool := req.MCP, ""
	var appr *approvals
	asks := req.Access == provider.AccessAsk || req.Access == provider.AccessWrite
	if len(d.PermCommand) > 0 && (len(req.MCP) > 0 || asks) { // approvals only matter with tools
		a, err := startApprovals(d.TempDir, send)
		if err != nil {
			return nil, &provider.Error{Code: provider.CodeUnavailable, Message: i18n.Sprintf("can't start approvals: %v", err)}
		}
		appr, tool = a, permTool
		servers = withPermissionServer(req.MCP, d.PermCommand, a.socket)
	}
	mcpConfig, cleanup := emptyMCP, func() {}
	if len(servers) > 0 {
		p, err := writeMCPConfig(d.TempDir, servers)
		if err != nil {
			if appr != nil {
				appr.close()
			}
			return nil, &provider.Error{Code: provider.CodeUnavailable, Message: i18n.Sprintf("can't write the MCP config: %v", err)}
		}
		mcpConfig, cleanup = p, func() { _ = os.Remove(p) }
	}
	if appr != nil {
		rm := cleanup
		cleanup = func() { appr.close(); rm() }
	}
	cmd := command(path, streamArgs(req, mcpConfig, tool, dir)...)
	cmd.Dir = req.Dir // claude starts the MCP servers in its own folder
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Stdin = strings.NewReader(prompt(req.Messages))
	var stderr tail
	cmd.Stderr = &stderr
	setProcessGroup(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cleanup()
		return nil, &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
	}

	stopped := make(chan struct{})
	go func() { // cancellation: SIGTERM to the group, then SIGKILL
		select {
		case <-ctx.Done():
			terminate(cmd)
			select {
			case <-stopped:
			case <-time.After(KillGrace):
				kill(cmd)
			}
		case <-stopped:
		}
	}()

	go func() {
		defer close(out)
		done := parse(stdout, send, appr != nil)
		_ = stdout.Close()
		werr := cmd.Wait()
		cleanup()
		close(stopped)
		switch {
		case ctx.Err() != nil:
			// Cancelled: the caller already knows; no error event.
		case done:
		case werr != nil:
			send(errEvent(provider.CodeUnavailable, i18n.Sprintf("claude exited: %v: %s", werr, stderr.String())))
		default:
			send(errEvent(provider.CodeStreamParse, i18n.T("claude ended without a result")))
		}
	}()
	return out, nil
}

func errEvent(code provider.Code, msg string) provider.Event {
	return provider.Event{Kind: provider.EventError, Err: &provider.Error{Code: code, Message: msg}}
}

// line is the part of a stream-json line we read.
type line struct {
	Type    string          `json:"type"`
	Event   json.RawMessage `json:"event"`
	Subtype string          `json:"subtype"`
	IsError bool            `json:"is_error"`
	Result  string          `json:"result"`
	Session string          `json:"session_id"`
	Usage   *struct {
		Input         int `json:"input_tokens"`
		CacheCreation int `json:"cache_creation_input_tokens"`
		CacheRead     int `json:"cache_read_input_tokens"`
		Output        int `json:"output_tokens"`
	} `json:"usage"`
	Cost    float64         `json:"total_cost_usd"`
	Message json.RawMessage `json:"message"`
	Servers []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"mcp_servers"`
	Denials []struct {
		Tool string `json:"tool_name"`
	} `json:"permission_denials"`
}

// message is the part of an `assistant` or `user` message we read.
type message struct {
	Content []block `json:"content"`
}

// block is one content block. Text blocks are already streamed as deltas;
// tool_use and tool_result blocks become ToolCall and ToolResult events.
type block struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"` // a string or a list of text blocks
	IsError   bool            `json:"is_error"`
}

// resultText flattens a tool_result content into text.
func resultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return string(raw)
	}
	var out []string
	for _, p := range parts {
		if p.Type == "text" {
			out = append(out, p.Text)
		} else {
			out = append(out, "["+p.Type+"]")
		}
	}
	return strings.Join(out, "\n")
}

func compactJSON(raw json.RawMessage) string {
	var b bytes.Buffer
	if len(raw) == 0 || json.Compact(&b, raw) != nil {
		return string(raw)
	}
	return b.String()
}

func warnEvent(msg string) provider.Event {
	return provider.Event{Kind: provider.EventWarning, Text: msg}
}

type streamEvent struct {
	Type  string `json:"type"`
	Delta struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"delta"`
}

// parse reads stream-json lines and reports whether a result line arrived.
// asked: the user already answered every denial in the TUI, so the result's
// permission_denials are not repeated as warnings.
func parse(r interface{ Read([]byte) (int, error) }, send func(provider.Event), asked bool) bool {
	names := map[string]string{} // tool_use id → tool name
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		raw := strings.TrimSpace(sc.Text())
		if raw == "" {
			continue
		}
		var l line
		if err := json.Unmarshal([]byte(raw), &l); err != nil || l.Type == "" {
			send(errEvent(provider.CodeStreamParse, i18n.Sprintf("unexpected output from claude: %.120s", raw)))
			continue
		}
		switch l.Type {
		case "stream_event":
			var se streamEvent
			if json.Unmarshal(l.Event, &se) == nil && se.Type == "content_block_delta" && se.Delta.Type == "text_delta" && se.Delta.Text != "" {
				send(provider.Event{Kind: provider.EventTextDelta, Text: se.Delta.Text})
			}
		case "system":
			if l.Subtype == "init" {
				for _, srv := range l.Servers {
					if srv.Status != "connected" {
						send(warnEvent(i18n.Sprintf("MCP server %q is not available (%s); the moon goes on without it", srv.Name, srv.Status)))
					}
				}
			}
		case "assistant", "user":
			var msg message
			if json.Unmarshal(l.Message, &msg) != nil {
				continue
			}
			for _, b := range msg.Content {
				switch b.Type {
				case "tool_use":
					names[b.ID] = b.Name
					send(provider.Event{Kind: provider.EventToolCall, Tool: &provider.ToolInfo{ID: b.ID, Name: b.Name, Input: compactJSON(b.Input)}})
				case "tool_result":
					send(provider.Event{Kind: provider.EventToolResult, Tool: &provider.ToolInfo{
						ID: b.ToolUseID, Name: names[b.ToolUseID], Output: resultText(b.Content), IsError: b.IsError,
					}})
				}
			}
		case "result":
			for _, d := range l.Denials {
				if asked {
					break
				}
				send(warnEvent(i18n.Sprintf("claude denied the tool %s: it isn't in this moon's allowlist", d.Tool)))
			}
			if l.Usage != nil {
				send(provider.Event{Kind: provider.EventUsage, Usage: &provider.Usage{
					In:      l.Usage.Input + l.Usage.CacheCreation + l.Usage.CacheRead,
					Out:     l.Usage.Output,
					Cached:  l.Usage.CacheRead,
					CostUSD: l.Cost,
				}})
			}
			if l.IsError {
				code := provider.CodeUnavailable
				if strings.Contains(strings.ToLower(l.Result), "limit") {
					code = provider.CodeRateLimited
				}
				send(errEvent(code, l.Result))
			} else {
				send(provider.Event{Kind: provider.EventDone, Text: l.Session})
			}
			return true
		default:
			// rate_limit_event and others: not needed for a turn.
		}
	}
	return false
}

// tail keeps the last 2 KiB written to it (the CLI's stderr).
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2048 {
		t.b = t.b[len(t.b)-2048:]
	}
	return len(p), nil
}

func (t *tail) String() string { return strings.TrimSpace(string(t.b)) }
