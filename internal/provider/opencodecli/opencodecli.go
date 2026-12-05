// Package opencodecli reaches models through the official `opencode` CLI, so
// moons use whatever providers the user logged in to with opencode. It only
// runs the CLI: it never reads, copies or refreshes opencode's auth file.
//
// Flags were read from `opencode --help` and `opencode run --help` of
// opencode 1.18.31; see docs/providers/opencode.md for what is confirmed.
package opencodecli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/cliproc"
)

// Driver is the opencode-cli driver.
type Driver struct {
	LookPath func(string) (string, error)
	Run      cliproc.Runner
	Timeout  time.Duration     // per probe; default 10 s
	Command  cliproc.Commander // builds the streaming command; nil uses exec.Command
	TempDir  string            // private (0700) parent of the empty run folder; "" uses os.TempDir()
	LogPath  string            // opencode's log, read for why a run is silent; "" reads none
}

// DenyPermission denies every opencode tool: "*" first, then each known
// tool by name in case a later opencode version stops honouring the
// wildcard for one of them.
const DenyPermission = `{"*":"deny","edit":"deny","bash":"deny","webfetch":"deny","read":"deny","glob":"deny","grep":"deny","list":"deny","task":"deny","websearch":"deny","codesearch":"deny","external_directory":"deny","todowrite":"deny"}`

// DenyConfig is the opencode config every run gets: every tool is denied
// and no MCP server is configured. A moon on opencode is chat-only.
const DenyConfig = `{"permission":` + DenyPermission + `,"mcp":{}}`

// strippedEnv are variables that would point opencode at another config
// (or a config folder) than the inline deny config; they are dropped.
// HOME, XDG_DATA_HOME and PATH stay so opencode still finds its login.
var strippedEnv = []string{"OPENCODE_CONFIG_CONTENT", "OPENCODE_PERMISSION", "OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "XDG_CONFIG_HOME"}

// confine runs cmd in dir with the deny-all config. The config goes
// through OPENCODE_CONFIG_CONTENT (opencode's inline config, merged last)
// and OPENCODE_PERMISSION; variables that select another config are
// removed, and the rest of the environment is inherited so opencode still
// finds its login.
func confine(cmd *exec.Cmd, dir string) {
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	out := make([]string, 0, len(env)+2)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if slices.Contains(strippedEnv, name) {
			continue
		}
		out = append(out, kv)
	}
	cmd.Env = append(out, "OPENCODE_CONFIG_CONTENT="+DenyConfig, "OPENCODE_PERMISSION="+DenyPermission)
	cmd.Dir = dir // an empty folder: nothing of the project to read or write
}

// runDir makes the empty run folder inside the private parent, with an
// empty .git folder so opencode's upward search for project config
// (opencode.json, .opencode/) stops there instead of reaching a shared
// temp folder or the user's home.
func runDir(parent string) (string, error) {
	dir, err := cliproc.RunDir(parent, "moons-opencode-")
	if err != nil {
		return "", err
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// ID implements provider.Driver.
func (d *Driver) ID() string { return "opencode-cli" }

// Provider implements provider.Driver.
func (d *Driver) Provider() string { return "opencode" }

var (
	versionRE = regexp.MustCompile(`\d+\.\d+\.\d+`)
	ansiRE    = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	credsRE   = regexp.MustCompile(`(\d+)\s+credentials?\b`)
	envRE     = regexp.MustCompile(`(\d+)\s+environment variables?\b`)
)

// Check implements provider.Driver: it finds `opencode`, reads its version and
// asks `opencode providers list` how many credentials it has. Only the counts
// are read; provider names, paths and account details are never surfaced.
func (d *Driver) Check(ctx context.Context) (provider.Status, error) {
	st := provider.Status{Provider: d.Provider(), Driver: d.ID(), Mode: provider.ModeSubscription}
	path, err := d.LookPath("opencode")
	if err != nil {
		st.State = provider.StateNotInstalled
		st.Hint = i18n.T("install opencode (https://opencode.ai), or use an API key")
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
		st.Hint = i18n.Sprintf("`opencode --version` failed: %v", err)
		return st, nil
	}
	st.Version = versionRE.FindString(string(out))

	out, err = d.Run(ctx, path, "providers", "list")
	text := ansiRE.ReplaceAllString(string(out), "")
	creds, cok := count(credsRE, text)
	envs, _ := count(envRE, text)
	if !cok {
		st.State = provider.StateError
		if err != nil {
			st.Hint = i18n.Sprintf("`opencode providers list` failed: %v", err)
		} else {
			st.Hint = i18n.T("unexpected output from `opencode providers list`")
		}
		return st, nil
	}
	if creds+envs == 0 {
		st.State = provider.StateNotLoggedIn
		st.Hint = i18n.T("run `opencode providers login`, then retry")
		return st, nil
	}
	st.State = provider.StateConnected
	return st, nil
}

func count(re *regexp.Regexp, s string) (int, bool) {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n, _ := strconv.Atoi(m[1])
	return n, true
}

// streamArgs builds the `opencode run` command line.
//   - `run --format json` ("raw JSON events"), `--pure` and `-m provider/model`
//     are confirmed in --help.
//   - The prompt goes on stdin, not argv. --help only documents the message
//     as positional arguments; reading piped stdin is what opencode's source
//     does, but it is not in --help (unconfirmed).
//   - There is no system prompt flag: the system text is sent in the prompt.
func streamArgs(req provider.Request) []string {
	args := []string{"run", "--format", "json", "--pure"}
	if req.Model != "" {
		args = append(args, "-m", req.Model)
	}
	return args
}

func prompt(req provider.Request) string {
	p := cliproc.Prompt(req.Messages)
	if req.System == "" {
		return p
	}
	return "<system>\n" + req.System + "\n</system>\n\n" + p
}

// Stream implements provider.Driver.
func (d *Driver) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	if len(req.Messages) == 0 {
		return nil, &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.T("no messages to send")}
	}
	path, err := d.LookPath("opencode")
	if err != nil {
		return nil, &provider.Error{Code: provider.CodeNotInstalled, Message: i18n.T("install opencode (https://opencode.ai), or use an API key")}
	}
	command := d.Command
	if command == nil {
		command = exec.Command
	}
	dir, err := runDir(d.TempDir)
	if err != nil {
		return nil, &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
	}
	cmd := command(path, streamArgs(req)...)
	confine(cmd, dir)
	cmd.Stdin = strings.NewReader(prompt(req))
	return cliproc.Start(ctx, cliproc.Spec{Name: "opencode", Cmd: cmd, Parse: parse, Cleanup: func() { _ = os.RemoveAll(dir) },
		Diagnose: func(since time.Time) *provider.Error { return diagnose(d.LogPath, since) },
		Hint:     i18n.T("Its model may be out of credit or rate-limited: run `opencode run \"hi\"` to see the error, and pick a model you can use with `opencode models`.")})
}

// event is one line of `opencode run --format json`. The shapes are pinned by
// the testdata fixtures (they follow opencode's message parts).
type event struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionID"`
	Part      *struct {
		Type   string `json:"type"`
		Text   string `json:"text"`
		Tool   string `json:"tool"`
		CallID string `json:"callID"`
		State  *struct {
			Status string          `json:"status"`
			Input  json.RawMessage `json:"input"`
			Output string          `json:"output"`
			Error  string          `json:"error"`
		} `json:"state"`
		Tokens *struct {
			Input     int `json:"input"`
			Output    int `json:"output"`
			Reasoning int `json:"reasoning"`
			Cache     struct {
				Read  int `json:"read"`
				Write int `json:"write"`
			} `json:"cache"`
		} `json:"tokens"`
		Cost float64 `json:"cost"`
	} `json:"part"`
	Error *struct {
		Name string `json:"name"`
		Data struct {
			Message string `json:"message"`
		} `json:"data"`
	} `json:"error"`
}

// parse maps opencode's JSON events and reports whether the run finished.
func parse(r io.Reader, send func(provider.Event)) bool {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var usage provider.Usage
	steps, session := 0, ""
	for sc.Scan() {
		raw := strings.TrimSpace(sc.Text())
		if raw == "" {
			continue
		}
		var e event
		if err := json.Unmarshal([]byte(raw), &e); err != nil || e.Type == "" {
			send(cliproc.ErrEvent(provider.CodeStreamParse, i18n.Sprintf("unexpected output from opencode: %.120s", raw)))
			continue
		}
		if e.SessionID != "" {
			session = e.SessionID
		}
		switch e.Type {
		case "text":
			if e.Part != nil && e.Part.Text != "" {
				send(provider.Event{Kind: provider.EventTextDelta, Text: e.Part.Text})
			}
		case "tool_use":
			if p := e.Part; p != nil && p.State != nil {
				info := &provider.ToolInfo{ID: p.CallID, Name: p.Tool, Input: string(p.State.Input), Output: p.State.Output}
				if p.State.Status == "error" {
					info.IsError, info.Output = true, p.State.Error
				}
				send(provider.Event{Kind: provider.EventToolResult, Tool: info})
			}
		case "step_finish":
			steps++
			if p := e.Part; p != nil {
				if tk := p.Tokens; tk != nil {
					usage.In += tk.Input + tk.Cache.Read + tk.Cache.Write
					usage.Out += tk.Output + tk.Reasoning
					usage.Cached += tk.Cache.Read
				}
				usage.CostUSD += p.Cost
			}
		case "error":
			name, msg := "", ""
			if e.Error != nil {
				name, msg = e.Error.Name, e.Error.Data.Message
			}
			if msg == "" {
				msg = name
			}
			send(cliproc.ErrEvent(errorCode(name, msg), msg))
			return true
		default:
			// step_start, reasoning and newer events: not needed for a text turn.
		}
	}
	if steps == 0 {
		return false
	}
	u := usage
	send(provider.Event{Kind: provider.EventUsage, Usage: &u})
	send(provider.Event{Kind: provider.EventDone, Text: session})
	return true
}

func errorCode(name, msg string) provider.Code {
	m := strings.ToLower(msg)
	switch {
	case name == "ProviderAuthError" || strings.Contains(m, "api key") || strings.Contains(m, "unauthorized"):
		return provider.CodeNotLoggedIn
	case strings.Contains(m, "rate limit") || strings.Contains(m, "429"):
		return provider.CodeRateLimited
	}
	return provider.CodeUnavailable
}
