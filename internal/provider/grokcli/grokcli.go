// Package grokcli reaches Grok through the official `grok` CLI (Grok Build),
// so moons run on the user's own Grok login. It only runs the CLI: it never
// reads, copies or refreshes Grok's credential files.
//
// Every flag used here was read from `grok --help` of grok 1.0.97; see
// docs/providers/grok.md for what is confirmed and what is not.
package grokcli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/anthropicwire"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/cliproc"
)

// Driver is the grok-cli driver.
type Driver struct {
	LookPath func(string) (string, error)
	Run      cliproc.Runner
	Timeout  time.Duration     // per probe; default 10 s
	Command  cliproc.Commander // builds the streaming command; nil uses exec.Command
	TempDir  string            // private (0700) parent of the prompt files; "" uses os.TempDir()
}

// ID implements provider.Driver.
func (d *Driver) ID() string { return "grok-cli" }

// Provider implements provider.Driver.
func (d *Driver) Provider() string { return "grok" }

var versionRE = regexp.MustCompile(`\d+\.\d+\.\d+`)

// Check implements provider.Driver. It finds `grok` and reads its version.
//
// The grok CLI has no documented "auth status" command (only `login` and
// `logout`), so Check can't ask it whether it is logged in without spending
// usage. An installed CLI is reported as connected; a logged-out CLI fails on
// the first turn with provider_not_logged_in.
func (d *Driver) Check(ctx context.Context) (provider.Status, error) {
	st := provider.Status{Provider: d.Provider(), Driver: d.ID(), Mode: provider.ModeSubscription}
	path, err := d.LookPath("grok")
	if err != nil {
		st.State = provider.StateNotInstalled
		st.Hint = i18n.T("install the Grok CLI, or use an API key")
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
		st.State = provider.StateError
		st.Hint = i18n.Sprintf("`grok --version` failed: %v", err)
		return st, nil
	}
	st.Version = versionRE.FindString(string(out))
	if st.Version == "" {
		st.State = provider.StateError
		st.Hint = i18n.T("unexpected output from `grok --version`")
		return st, nil
	}
	st.State = provider.StateConnected
	return st, nil
}

// streamArgs builds the headless command line. The prompt and system prompt
// go through files, not argv.
//   - `--prompt-file`: "Single-turn prompt from a file" (confirmed in --help).
//   - `--output-format streaming-messages-json`: "NDJSON in the Anthropic
//     Messages API wire format" (confirmed in --help; the event shapes are
//     assumed to match the Messages API and are pinned by testdata fixtures).
//   - `--include-partial-messages`: text deltas (confirmed in --help).
//   - `--no-memory`, `--no-subagents`, `--disable-web-search`: keep a moon to
//     what its moon.yaml allows (confirmed in --help). Tools arrive in US-5.
//   - `--system-prompt-file`, `-m`: confirmed in --help.
//
// builtinTools are grok 1.0.97's built-in tools (from its init message).
var builtinTools = []string{
	"run_terminal_command", "read_file", "search_replace", "list_dir", "grep",
	"kill_command_or_subagent", "todo_write", "get_command_or_subagent_output",
	"scheduler_create", "scheduler_delete", "scheduler_list", "monitor",
	"search_tool", "use_tool", "workflow", "enter_plan_mode", "exit_plan_mode",
	"ask_user_question", "send_feedback", "image_gen", "image_edit",
	"image_to_video", "reference_to_video", "write",
}

// envelope is one line of grok's streaming-messages-json output: Messages
// API events wrapped as stream_event, plus system, assistant and result
// lines (the same shape as claude's stream-json).
type envelope struct {
	Type    string          `json:"type"`
	Event   json.RawMessage `json:"event"`
	IsError bool            `json:"is_error"`
	Result  string          `json:"result"`
	Cost    float64         `json:"total_cost_usd"`
	Usage   *struct {
		Input   int `json:"input_tokens"`
		Cached  int `json:"cache_read_input_tokens"`
		Created int `json:"cache_creation_input_tokens"`
		Output  int `json:"output_tokens"`
	} `json:"usage"`
}

func streamArgs(req provider.Request, promptFile, systemFile string) []string {
	args := []string{
		"--prompt-file", promptFile,
		"--output-format", "streaming-messages-json",
		"--include-partial-messages",
		"--no-memory", "--no-subagents", "--disable-web-search",
		// Moons are chat-only on grok: `--tools ""` is ignored (checked with
		// grok 1.0.97), so every built-in tool is removed by name, and
		// dontAsk refuses any tool a newer grok adds that isn't listed here.
		"--disallowed-tools", strings.Join(builtinTools, ","),
		"--permission-mode", "dontAsk",
	}
	if systemFile != "" {
		args = append(args, "--system-prompt-file", systemFile)
	}
	if req.Model != "" {
		args = append(args, "-m", req.Model)
	}
	return args
}

// Stream implements provider.Driver.
func (d *Driver) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	if len(req.Messages) == 0 {
		return nil, &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.T("no messages to send")}
	}
	path, err := d.LookPath("grok")
	if err != nil {
		return nil, &provider.Error{Code: provider.CodeNotInstalled, Message: i18n.T("install the Grok CLI, or use an API key")}
	}
	dir, err := cliproc.RunDir(d.TempDir, "moons-grok-")
	if err != nil {
		return nil, &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	promptFile := filepath.Join(dir, "prompt.txt")
	if err := os.WriteFile(promptFile, []byte(cliproc.Prompt(req.Messages)), 0o600); err != nil {
		cleanup()
		return nil, &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
	}
	systemFile := ""
	if req.System != "" {
		systemFile = filepath.Join(dir, "system.txt")
		if err := os.WriteFile(systemFile, []byte(req.System), 0o600); err != nil {
			cleanup()
			return nil, &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
		}
	}
	command := d.Command
	if command == nil {
		command = exec.Command
	}
	work := filepath.Join(dir, "work")
	if err := os.Mkdir(work, 0o700); err != nil {
		cleanup()
		return nil, &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
	}
	cmd := command(path, streamArgs(req, promptFile, systemFile)...)
	cmd.Dir = work // an empty folder: nothing of the project for the agent to read
	return cliproc.Start(ctx, cliproc.Spec{
		Name:     "grok",
		Cmd:      cmd,
		Parse:    parse,
		Cleanup:  cleanup,
		Classify: classify,
	})
}

// classify maps a failed exit to an error code from what grok printed.
func classify(stderr string) provider.Code {
	s := strings.ToLower(stderr)
	switch {
	case strings.Contains(s, "not logged in"), strings.Contains(s, "grok login"), strings.Contains(s, "sign in"), strings.Contains(s, "unauthorized"):
		return provider.CodeNotLoggedIn
	case strings.Contains(s, "rate limit"), strings.Contains(s, "usage limit"):
		return provider.CodeRateLimited
	}
	return provider.CodeUnavailable
}

// message is a whole Messages API message, which grok may print beside or
// instead of the deltas.
type message struct {
	Type    string `json:"type"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Usage *struct {
		Input   int `json:"input_tokens"`
		Cached  int `json:"cache_read_input_tokens"`
		Created int `json:"cache_creation_input_tokens"`
		Output  int `json:"output_tokens"`
	} `json:"usage"`
}

// parse reads NDJSON Messages API events and reports whether the reply ended.
func parse(r io.Reader, send func(provider.Event)) bool {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var dec anthropicwire.Decoder
	sawText, failed, whole := false, false, false
	var wholeUsage provider.Usage
	cost := 0.0
	wrapped := func(e provider.Event) {
		switch e.Kind {
		case provider.EventTextDelta:
			sawText = true
		case provider.EventError:
			failed = true
		}
		send(e)
	}
	for sc.Scan() {
		raw := strings.TrimSpace(sc.Text())
		if raw == "" {
			continue
		}
		var env envelope
		if json.Unmarshal([]byte(raw), &env) == nil {
			switch env.Type {
			case "stream_event":
				raw = string(env.Event)
			case "system", "assistant", "user":
				continue // init, and whole messages the deltas already carried
			case "result":
				if env.IsError {
					wrapped(cliproc.ErrEvent(provider.CodeUnavailable, i18n.Sprintf("grok failed: %.200s", env.Result)))
				} else if !sawText && env.Result != "" {
					wrapped(provider.Event{Kind: provider.EventTextDelta, Text: env.Result})
				}
				cost = env.Cost
				// The result line ends the reply even when no stream events
				// came (grok without --include-partial-messages).
				if env.Usage != nil && !dec.Stopped {
					whole = true
					// input_tokens leaves out the cache; In counts all the input.
					wholeUsage = provider.Usage{In: env.Usage.Input + env.Usage.Cached + env.Usage.Created, Cached: env.Usage.Cached, Out: env.Usage.Output}
				}
				continue
			}
		}
		var m message
		if json.Unmarshal([]byte(raw), &m) == nil && m.Type == "message" {
			whole = true
			if !sawText {
				for _, c := range m.Content {
					if c.Type == "text" && c.Text != "" {
						send(provider.Event{Kind: provider.EventTextDelta, Text: c.Text})
					}
				}
			}
			if m.Usage != nil {
				wholeUsage.In += m.Usage.Input + m.Usage.Cached + m.Usage.Created
				wholeUsage.Cached += m.Usage.Cached
				wholeUsage.Out += m.Usage.Output
			}
			continue
		}
		if !dec.Handle([]byte(raw), wrapped) {
			send(cliproc.ErrEvent(provider.CodeStreamParse, i18n.Sprintf("unexpected output from grok: %.120s", raw)))
		}
	}
	if failed {
		return true
	}
	if !dec.Stopped && !whole {
		return false
	}
	u := dec.Usage()
	if !dec.Stopped {
		u.Usage = &wholeUsage
	}
	if u.Usage != nil && cost > 0 {
		u.Usage.CostUSD = cost
	}
	send(u)
	send(provider.Event{Kind: provider.EventDone})
	return true
}
