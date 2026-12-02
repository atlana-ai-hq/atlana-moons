package claudecli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// KillGrace is how long a cancelled `claude` gets after SIGTERM before SIGKILL.
const KillGrace = 3 * time.Second

// Commander builds the command to run; tests replace it to replay fixtures.
type Commander func(name string, args ...string) *exec.Cmd

// streamArgs builds the `claude -p` command line. The moon's context is sent
// on stdin. The user's own settings, hooks and MCP servers are not loaded: a
// moon sees only what its moon.yaml allows (tools arrive in US-5).
func streamArgs(req provider.Request) []string {
	args := []string{
		"-p",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--setting-sources", "",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--tools", "",
		"--system-prompt", req.System,
	}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	return args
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
	cmd := command(path, streamArgs(req)...)
	cmd.Stdin = strings.NewReader(prompt(req.Messages))
	var stderr tail
	cmd.Stderr = &stderr
	setProcessGroup(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
	}

	out := make(chan provider.Event, 64)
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
		send := func(e provider.Event) {
			select {
			case out <- e:
			case <-ctx.Done():
			}
		}
		done := parse(stdout, send)
		_ = stdout.Close()
		werr := cmd.Wait()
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
	Cost float64 `json:"total_cost_usd"`
}

type streamEvent struct {
	Type  string `json:"type"`
	Delta struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"delta"`
}

// parse reads stream-json lines and reports whether a result line arrived.
func parse(r interface{ Read([]byte) (int, error) }, send func(provider.Event)) bool {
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
		case "result":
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
			// system, assistant, user, rate_limit_event…: not needed for a text turn.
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
