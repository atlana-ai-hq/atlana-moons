// Package geminicli reaches Gemini through the official Antigravity CLI
// (`agy`), so moons run on the user's own Google login (US-15). It only runs
// the CLI: it never reads, copies or refreshes its credentials.
//
// Flags and output were checked with agy 1.5.20 (see testdata/pong.ndjson,
// a real recording):
//   - `-p=<prompt>` runs one turn headless. agy has no prompt-file flag, and
//     its stream-json input format isn't documented, so the prompt (with the
//     system prompt in front) goes in argv: it is visible in the process
//     list and limited by the OS argument size.
//   - `--output-format stream-json`: NDJSON `step_update` events with
//     `text_delta`, then a `result` event with status and usage.
//   - `--mode plan` and `--sandbox` keep the agent read-only and its terminal
//     restricted. agy has no flag to turn its tools off, so a moon on agy is
//     not strictly chat-only. MCP servers aren't passed (they'd have to be
//     added to agy's own config).
//   - `agy models` lists models without spending tokens; Check uses it to
//     see whether the CLI is logged in.
package geminicli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/cliproc"
)

// Binary is the CLI's name.
const Binary = "agy"

// MaxPrompt caps the prompt passed in argv (macOS allows about 1 MiB in all).
const MaxPrompt = 512 * 1024

// Driver is the gemini-cli driver.
type Driver struct {
	LookPath func(string) (string, error)
	Run      cliproc.Runner
	Timeout  time.Duration     // per probe; default 20 s (agy models calls the network)
	Command  cliproc.Commander // builds the streaming command; nil uses exec.Command
	TempDir  string            // the empty folder agy runs in; "" uses os.TempDir()
}

// ID implements provider.Driver.
func (d *Driver) ID() string { return "gemini-cli" }

// Provider implements provider.Driver.
func (d *Driver) Provider() string { return "gemini" }

var versionRE = regexp.MustCompile(`\d+\.\d+\.\d+`)

func installHint() string {
	return i18n.T("install the Antigravity CLI (agy), or use an API key")
}

// Check implements provider.Driver: `agy --version`, then `agy models`,
// which fails when the CLI isn't logged in and spends no tokens.
func (d *Driver) Check(ctx context.Context) (provider.Status, error) {
	st := provider.Status{Provider: d.Provider(), Driver: d.ID(), Mode: provider.ModeSubscription}
	path, err := d.LookPath(Binary)
	if err != nil {
		st.State, st.Hint = provider.StateNotInstalled, installHint()
		return st, nil
	}
	timeout := d.Timeout
	if timeout == 0 {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := d.Run(ctx, path, "--version")
	if err != nil {
		st.State, st.Hint = provider.StateError, i18n.Sprintf("`agy --version` failed: %v", err)
		return st, nil
	}
	st.Version = versionRE.FindString(string(out))
	if out, err := d.Run(ctx, path, "models"); err != nil || !strings.Contains(string(out), "gemini") {
		st.State, st.Hint = provider.StateNotLoggedIn, i18n.T("run `agy` once and sign in, then `moons login gemini`")
		return st, nil
	}
	st.State = provider.StateConnected
	return st, nil
}

// streamArgs builds the headless command line.
func streamArgs(req provider.Request, prompt string) []string {
	args := []string{"--output-format", "stream-json", "--mode", "plan", "--sandbox"}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	return append(args, "-p="+prompt)
}

// prompt is the system prompt, then the conversation.
func prompt(req provider.Request) string {
	p := cliproc.Prompt(req.Messages)
	if req.System != "" {
		p = "<system>\n" + req.System + "\n</system>\n\n" + p
	}
	return p
}

// Stream implements provider.Driver.
func (d *Driver) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	if len(req.Messages) == 0 {
		return nil, &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.T("no messages to send")}
	}
	p := prompt(req)
	if len(p) > MaxPrompt {
		return nil, &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.T("the conversation is too long to pass to agy; lower context.max_tokens or use the Gemini API key")}
	}
	path, err := d.LookPath(Binary)
	if err != nil {
		return nil, &provider.Error{Code: provider.CodeNotInstalled, Message: installHint()}
	}
	dir, err := os.MkdirTemp(d.TempDir, "moons-gemini-")
	if err != nil {
		return nil, &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
	}
	command := d.Command
	if command == nil {
		command = exec.Command
	}
	cmd := command(path, streamArgs(req, p)...)
	cmd.Dir = dir // an empty folder: nothing of the project for the agent to read
	return cliproc.Start(ctx, cliproc.Spec{
		Name:     Binary,
		Cmd:      cmd,
		Parse:    parse,
		Cleanup:  func() { _ = os.RemoveAll(dir) },
		Classify: classify,
	})
}

// classify maps a failed exit to an error code from what agy printed.
func classify(stderr string) provider.Code {
	s := strings.ToLower(stderr)
	switch {
	case strings.Contains(s, "sign in"), strings.Contains(s, "login"), strings.Contains(s, "unauthenticated"), strings.Contains(s, "unauthorized"):
		return provider.CodeNotLoggedIn
	case strings.Contains(s, "quota"), strings.Contains(s, "rate limit"), strings.Contains(s, "resource exhausted"):
		return provider.CodeRateLimited
	}
	return provider.CodeUnavailable
}

type usage struct {
	Input    int `json:"input_tokens"`
	Output   int `json:"output_tokens"`
	Thinking int `json:"thinking_tokens"`
	Cached   int `json:"cache_read_tokens"`
}

type line struct {
	Event string `json:"event"`
	Step  *struct {
		StepType  string `json:"step_type"`
		TextDelta string `json:"text_delta"`
	} `json:"step_update"`
	Result *struct {
		Status   string `json:"status"`
		Response string `json:"response"`
		Error    string `json:"error"`
		Usage    *usage `json:"usage"`
	} `json:"result"`
}

// parse reads agy's NDJSON and reports whether the reply ended.
func parse(r io.Reader, send func(provider.Event)) bool {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	sawText := false
	for sc.Scan() {
		raw := strings.TrimSpace(sc.Text())
		if raw == "" {
			continue
		}
		var l line
		if err := json.Unmarshal([]byte(raw), &l); err != nil {
			send(provider.Event{Kind: provider.EventError, Err: &provider.Error{Code: provider.CodeStreamParse, Message: i18n.Sprintf("unexpected output from %s: %.120s", Binary, raw)}})
			return true
		}
		switch {
		case l.Event == "step_update" && l.Step != nil && l.Step.StepType == "agent_response" && l.Step.TextDelta != "":
			sawText = true
			send(provider.Event{Kind: provider.EventTextDelta, Text: l.Step.TextDelta})
		case l.Event == "result" && l.Result != nil:
			res := l.Result
			if res.Status != "SUCCESS" {
				msg := res.Error
				if msg == "" {
					msg = i18n.Sprintf("agy ended with status %s", res.Status)
				}
				send(provider.Event{Kind: provider.EventError, Err: &provider.Error{Code: classify(msg), Message: msg}})
				return true
			}
			if !sawText && res.Response != "" {
				send(provider.Event{Kind: provider.EventTextDelta, Text: res.Response})
			}
			u := provider.Usage{}
			if res.Usage != nil {
				u = provider.Usage{In: res.Usage.Input, Out: res.Usage.Output + res.Usage.Thinking, Cached: res.Usage.Cached}
			}
			send(provider.Event{Kind: provider.EventUsage, Usage: &u})
			send(provider.Event{Kind: provider.EventDone})
			return true
		}
	}
	return false
}
