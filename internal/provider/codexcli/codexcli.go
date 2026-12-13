// Package codexcli reaches OpenAI through the official Codex CLI (`codex`),
// so moons run on the user's own ChatGPT login (US-15). It only runs the
// CLI: it never reads, copies or refreshes its credentials.
//
// Flags and output were checked with codex-cli 0.174.0 (see
// testdata/hello.ndjson and testdata/bad_model.ndjson, real recordings):
//   - `codex exec --json -` runs one turn headless and reads the prompt from
//     stdin, so it never shows in the process list.
//   - `--json` prints NDJSON events: `thread.started`, `turn.started`,
//     `item.started` / `item.completed` and `turn.completed` with usage, or
//     `error` and `turn.failed`. It does not stream tokens: each
//     `agent_message` item arrives whole, so a reply shows up in one piece
//     (noted in `moons login`).
//   - `-s read-only` and `--ephemeral` keep the agent read-only and leave no
//     session behind; it runs in an empty folder (`-C`). `codex exec` rejects
//     approval requests on its own, so nothing runs that would need one.
//     With `access` (US-37) it runs in the moon's folder instead: read keeps
//     `-s read-only`, write uses `-s workspace-write` without its default
//     $TMPDIR and /tmp roots, so writes stay inside the folder. There is no
//     ask: nothing can prompt.
//   - MCP servers go in through `-c mcp_servers.<name>.…` overrides; Codex's
//     own config and approvals still apply to them.
//   - `codex login status` spends no tokens; Check uses its exit code (it
//     prints the status on stderr).
package codexcli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/cliproc"
)

// Binary is the CLI's name.
const Binary = "codex"

// Driver is the Codex CLI driver.
type Driver struct {
	LookPath func(string) (string, error)
	Run      cliproc.Runner
	Timeout  time.Duration     // per probe; default 10 s
	Command  cliproc.Commander // builds the streaming command; nil uses exec.Command
	TempDir  string            // private (0700) parent of the empty run folder; "" uses os.TempDir()
}

// ID implements provider.Driver.
func (d *Driver) ID() string { return "codex-cli" }

// Provider implements provider.Driver.
func (d *Driver) Provider() string { return "openai" }

// PassesMCP: servers go in through -c mcp_servers overrides.
func (d *Driver) PassesMCP() bool { return true }

// Capabilities: read and write through Codex's sandbox (US-37). There is no
// ask: `codex exec` can't prompt.
func (d *Driver) Capabilities() []string {
	return []string{provider.AccessRead, provider.AccessWrite}
}

// LimitsTools: codex gets whole servers, without Request.AllowedTools.
func (d *Driver) LimitsTools() bool { return false }

var versionRE = regexp.MustCompile(`\d+\.\d+\.\d+`)

func installHint() string {
	return i18n.T("install the Codex CLI (codex), or use an API key")
}

// Check implements provider.Driver: `codex --version`, then
// `codex login status`, which exits non-zero when nobody is logged in.
func (d *Driver) Check(ctx context.Context) (provider.Status, error) {
	st := provider.Status{Provider: d.Provider(), Driver: d.ID(), Mode: provider.ModeSubscription}
	path, err := d.LookPath(Binary)
	if err != nil {
		st.State, st.Hint = provider.StateNotInstalled, installHint()
		return st, nil
	}
	timeout := d.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := d.Run(ctx, path, "--version")
	if err != nil {
		st.State, st.Hint = provider.StateError, i18n.Sprintf("`codex --version` failed: %v", err)
		return st, nil
	}
	st.Version = versionRE.FindString(string(out))
	// codex 0.174 prints its status on stderr, which Run drops: the exit code
	// decides, and stdout only adds the login kind when a version prints it.
	out, err = d.Run(ctx, path, "login", "status")
	status := strings.ToLower(string(out))
	if err != nil || strings.Contains(status, "not logged in") {
		st.State, st.Hint = provider.StateNotLoggedIn, i18n.T("run `codex login`, then `moons login openai`")
		return st, nil
	}
	switch {
	case strings.Contains(status, "chatgpt"):
		st.Plan = "ChatGPT"
	case strings.Contains(status, "api key"):
		st.Plan = "API key"
	}
	st.State = provider.StateConnected
	st.Hint = i18n.T("replies arrive whole, not streamed")
	return st, nil
}

// streamArgs builds the headless command line; the prompt comes on stdin.
// dir is the folder codex works in: an empty one without access, the
// moon's folder with it (US-37). Only access write loosens the sandbox, to
// workspace-write: writes stay inside dir.
func streamArgs(req provider.Request, dir string) []string {
	sandbox := "read-only"
	if req.Access == provider.AccessWrite {
		sandbox = "workspace-write"
	}
	args := []string{"exec", "--json", "--skip-git-repo-check", "--ephemeral", "-s", sandbox, "-C", dir}
	if req.Access == provider.AccessWrite {
		// workspace-write also lets codex write to $TMPDIR and /tmp; keep
		// writes in dir (checked live, codex-cli 0.174.0).
		args = append(args, "-c", "sandbox_workspace_write.exclude_tmpdir_env_var=true",
			"-c", "sandbox_workspace_write.exclude_slash_tmp=true")
	}
	if req.Model != "" {
		args = append(args, "-m", req.Model)
	}
	for _, s := range req.MCP {
		args = append(args, mcpArgs(s)...)
	}
	return append(args, "-")
}

// mcpArgs passes one MCP server as `-c` TOML overrides.
func mcpArgs(s provider.MCPServer) []string {
	key := "mcp_servers." + tomlString(s.Name) + "."
	args := []string{"-c", key + "command=" + tomlString(s.Command)}
	if len(s.Args) > 0 {
		quoted := make([]string, len(s.Args))
		for i, a := range s.Args {
			quoted[i] = tomlString(a)
		}
		args = append(args, "-c", key+"args=["+strings.Join(quoted, ",")+"]")
	}
	if len(s.Env) > 0 {
		names := make([]string, 0, len(s.Env))
		for k := range s.Env {
			names = append(names, k)
		}
		sort.Strings(names)
		pairs := make([]string, len(names))
		for i, k := range names {
			pairs[i] = tomlString(k) + "=" + tomlString(s.Env[k])
		}
		args = append(args, "-c", key+"env={"+strings.Join(pairs, ",")+"}")
	}
	return args
}

// tomlString quotes s as a TOML basic string (JSON's escapes are valid TOML).
func tomlString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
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
	path, err := d.LookPath(Binary)
	if err != nil {
		return nil, &provider.Error{Code: provider.CodeNotInstalled, Message: installHint()}
	}
	var dir string
	cleanup := func() {}
	switch req.Access {
	case "": // an empty folder: nothing of the project for the agent to read
		if dir, err = cliproc.RunDir(d.TempDir, "moons-codex-"); err != nil {
			return nil, &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
		}
		cleanup = func() { _ = os.RemoveAll(dir) }
	case provider.AccessRead, provider.AccessWrite:
		if dir, err = provider.AccessDir(req.Dir); err != nil {
			return nil, &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
		}
	default:
		return nil, &provider.Error{Code: provider.CodeAccessUnsupported,
			Message: i18n.Sprintf("codex can't do `access: %s`; use read or write", req.Access)}
	}
	command := d.Command
	if command == nil {
		command = exec.Command
	}
	cmd := command(path, streamArgs(req, dir)...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(prompt(req))
	return cliproc.Start(ctx, cliproc.Spec{
		Name:     Binary,
		Cmd:      cmd,
		Parse:    parse,
		Cleanup:  cleanup,
		Classify: classify,
		Hint:     i18n.T("Its model may be out of quota: run `codex exec \"hi\"` to see the error."),
	})
}

// classify maps an error message or stderr tail to an error code.
func classify(msg string) provider.Code {
	s := strings.ToLower(msg)
	switch {
	case strings.Contains(s, "not logged in"), strings.Contains(s, "codex login"), strings.Contains(s, "unauthorized"), strings.Contains(s, "401"):
		return provider.CodeNotLoggedIn
	case strings.Contains(s, "usage limit"), strings.Contains(s, "quota"):
		return provider.CodeQuotaExceeded
	case strings.Contains(s, "rate limit"), strings.Contains(s, "429"):
		return provider.CodeRateLimited
	}
	return provider.CodeUnavailable
}

type item struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Message string `json:"message"`
}

type line struct {
	Type    string `json:"type"`
	Item    *item  `json:"item"`
	Message string `json:"message"`
	Error   *struct {
		Message string `json:"message"`
	} `json:"error"`
	Usage *struct {
		Input     int `json:"input_tokens"`
		Cached    int `json:"cached_input_tokens"`
		Output    int `json:"output_tokens"`
		Reasoning int `json:"reasoning_output_tokens"`
	} `json:"usage"`
}

// parse reads codex's NDJSON and reports whether the reply ended.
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
			send(cliproc.ErrEvent(provider.CodeStreamParse, i18n.Sprintf("unexpected output from %s: %.120s", Binary, raw)))
			return true
		}
		switch l.Type {
		case "item.completed":
			if l.Item == nil {
				continue
			}
			switch l.Item.Type {
			case "agent_message":
				if l.Item.Text == "" {
					continue
				}
				text := l.Item.Text
				if sawText {
					text = "\n\n" + text
				}
				sawText = true
				send(provider.Event{Kind: provider.EventTextDelta, Text: text})
			case "error": // a non-fatal notice, e.g. unknown model metadata
				send(provider.Event{Kind: provider.EventWarning, Text: l.Item.Message})
			}
		case "turn.failed":
			msg := l.Message
			if l.Error != nil && l.Error.Message != "" {
				msg = l.Error.Message
			}
			if msg == "" {
				msg = i18n.T("codex ended the turn with an error")
			}
			send(cliproc.ErrEvent(classify(msg), msg))
			return true
		case "turn.completed":
			u := provider.Usage{}
			if l.Usage != nil {
				u = provider.Usage{In: l.Usage.Input, Out: l.Usage.Output + l.Usage.Reasoning, Cached: l.Usage.Cached}
			}
			send(provider.Event{Kind: provider.EventUsage, Usage: &u})
			send(provider.Event{Kind: provider.EventDone})
			return true
		}
	}
	return false
}
