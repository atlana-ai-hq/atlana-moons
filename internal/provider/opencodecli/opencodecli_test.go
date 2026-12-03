package opencodecli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// listLoggedOut was recorded from `opencode providers list` (opencode 1.18.31),
// ANSI kept. The logged-in and env-only lists follow the same layout but were
// written by hand: no logged-in opencode was available to record them.
const (
	listLoggedOut = "\x1b[0m\n┌  Credentials \x1b[90m~/.local/share/opencode/auth.json\n│\n└  0 credentials\n"
	listLoggedIn  = "\x1b[0m\n┌  Credentials \x1b[90m~/.local/share/opencode/auth.json\n│\n●  Anthropic \x1b[90moauth\n│\n└  1 credentials\n"
	listEnvOnly   = "┌  Credentials ~/.local/share/opencode/auth.json\n│\n└  0 credentials\n\n┌  Environment\n│\n●  OpenAI \x1b[90mOPENAI_API_KEY\n│\n└  1 environment variable\n"
)

func TestCheck(t *testing.T) {
	cases := []struct {
		name      string
		installed bool
		list      string
		listErr   error
		want      provider.State
	}{
		{name: "missing", want: provider.StateNotInstalled},
		{name: "logged out", installed: true, list: listLoggedOut, want: provider.StateNotLoggedIn},
		{name: "logged in", installed: true, list: listLoggedIn, want: provider.StateConnected},
		{name: "env only", installed: true, list: listEnvOnly, want: provider.StateConnected},
		{name: "garbage", installed: true, list: "hello", want: provider.StateError},
		{name: "list fails", installed: true, listErr: errors.New("exit status 1"), want: provider.StateError},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var calls []string
			d := &Driver{
				LookPath: func(n string) (string, error) {
					if !c.installed {
						return "", exec.ErrNotFound
					}
					return "/fake/" + n, nil
				},
				Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
					calls = append(calls, strings.Join(args, " "))
					if args[0] == "--version" {
						return []byte("1.18.31\n"), nil
					}
					return []byte(c.list), c.listErr
				},
			}
			st, _ := d.Check(context.Background())
			if st.State != c.want {
				t.Fatalf("state %s, want %s (%q)", st.State, c.want, st.Hint)
			}
			if st.Provider != "opencode" || st.Driver != "opencode-cli" {
				t.Errorf("identity %+v", st)
			}
			if c.installed && st.Version != "1.18.31" {
				t.Errorf("version %q", st.Version)
			}
			if strings.Contains(st.Hint+st.Plan, "Anthropic") || strings.Contains(st.Hint+st.Plan, "auth.json") {
				t.Errorf("status leaks credential details: %+v", st)
			}
			if c.installed && strings.Join(calls, "|") != "--version|providers list" {
				t.Errorf("calls %v", calls)
			}
		})
	}
}

// TestHelperProcess plays the `opencode` CLI: it checks the prompt came on stdin.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("MOONS_HELPER") != "1" {
		return
	}
	in, _ := io.ReadAll(os.Stdin)
	if !strings.Contains(string(in), "hi") || !strings.Contains(string(in), "<system>") {
		os.Stderr.WriteString("no prompt on stdin")
		os.Exit(9)
	}
	// The driver runs the CLI in a folder that holds only the empty .git
	// marker.
	if ents, err := os.ReadDir("."); err != nil || len(ents) != 1 || ents[0].Name() != ".git" || !ents[0].IsDir() {
		os.Stderr.WriteString("working folder not empty")
		os.Exit(8)
	}
	switch mode := os.Getenv("MOONS_MODE"); mode {
	case "crash":
		os.Stderr.WriteString("boom")
		os.Exit(2)
	default:
		b, _ := os.ReadFile(mode)
		os.Stdout.Write(b)
	}
	os.Exit(0)
}

func helper(mode string, gotArgs *[]string) *Driver {
	if abs, err := filepath.Abs(mode); err == nil && strings.HasPrefix(mode, "testdata/") {
		mode = abs
	}
	return &Driver{
		LookPath: func(string) (string, error) { return "/fake/opencode", nil },
		Command: func(_ string, args ...string) *exec.Cmd {
			if gotArgs != nil {
				*gotArgs = args
			}
			cmd := exec.Command(os.Args[0], "-test.run=TestHelperProcess")
			cmd.Env = append(os.Environ(), "MOONS_HELPER=1", "MOONS_MODE="+mode)
			return cmd
		},
	}
}

var req = provider.Request{System: "You are moon-o.", Model: "anthropic/claude-sonnet-5-5", Messages: []provider.Message{{Role: "user", Text: "hi"}}}

type result struct {
	text   string
	usage  *provider.Usage
	done   string
	tools  []*provider.ToolInfo
	errors []*provider.Error
}

func run(t *testing.T, d *Driver) result {
	t.Helper()
	ch, err := d.Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	var r result
	for e := range ch {
		switch e.Kind {
		case provider.EventTextDelta:
			r.text += e.Text
		case provider.EventUsage:
			r.usage = e.Usage
		case provider.EventDone:
			r.done = "done:" + e.Text
		case provider.EventToolResult:
			r.tools = append(r.tools, e.Tool)
		case provider.EventError:
			r.errors = append(r.errors, e.Err)
		}
	}
	return r
}

func TestStreamNormal(t *testing.T) {
	var args []string
	r := run(t, helper("testdata/normal.jsonl", &args))
	if r.text != "Hello from opencode." || r.done != "done:ses_1" || len(r.errors) > 0 {
		t.Fatalf("%+v", r)
	}
	if u := r.usage; u == nil || u.In != 130 || u.Out != 10 || u.Cached != 30 || u.CostUSD != 0.0021 {
		t.Errorf("usage %+v", r.usage)
	}
	if got := strings.Join(args, " "); got != "run --format json --pure -m anthropic/claude-sonnet-5-5" {
		t.Errorf("args %q", got)
	}
}

func TestStreamTools(t *testing.T) {
	r := run(t, helper("testdata/tools.jsonl", nil))
	if r.text != "Done." || len(r.tools) != 1 || r.tools[0].Name != "read" || r.tools[0].Output != "# moons" {
		t.Fatalf("%+v", r)
	}
	if r.usage.In != 160 || r.usage.Out != 7 {
		t.Errorf("usage summed over steps: %+v", r.usage)
	}
}

func TestStreamUnknownEvent(t *testing.T) {
	r := run(t, helper("testdata/unknown.jsonl", nil))
	if r.text != "ok" || r.done == "" {
		t.Fatalf("%+v", r)
	}
	if len(r.errors) != 1 || r.errors[0].Code != provider.CodeStreamParse {
		t.Errorf("only the non-JSON line is an error: %+v", r.errors)
	}
}

func TestStreamLoggedOut(t *testing.T) {
	r := run(t, helper("testdata/auth-error.jsonl", nil))
	if r.done != "" || len(r.errors) != 1 || r.errors[0].Code != provider.CodeNotLoggedIn {
		t.Fatalf("%+v", r.errors)
	}
}

func TestStreamCrash(t *testing.T) {
	r := run(t, helper("crash", nil))
	if len(r.errors) != 1 || r.errors[0].Code != provider.CodeUnavailable || !strings.Contains(r.errors[0].Message, "boom") {
		t.Fatalf("%+v", r.errors)
	}
}

func TestStreamConfined(t *testing.T) {
	parent := t.TempDir()
	var cmd *exec.Cmd
	d := helper("testdata/normal.jsonl", nil)
	d.TempDir = parent
	inner := d.Command
	d.Command = func(name string, args ...string) *exec.Cmd {
		cmd = inner(name, args...)
		return cmd
	}
	r := run(t, d)
	if len(r.errors) > 0 {
		t.Fatalf("%+v", r.errors[0])
	}
	if cmd.Dir == "" || filepath.Dir(cmd.Dir) != parent {
		t.Errorf("dir %q is not a temp folder under %q", cmd.Dir, parent)
	}
	if _, err := os.Stat(cmd.Dir); !os.IsNotExist(err) {
		t.Errorf("run folder not removed: %v", err)
	}
	env := strings.Join(cmd.Env, "\n")
	for _, want := range []string{
		"OPENCODE_CONFIG_CONTENT=" + DenyConfig,
		"OPENCODE_PERMISSION=" + DenyPermission,
		"MOONS_HELPER=1",
	} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %q", want)
		}
	}
	for _, perm := range []string{`"*":"deny"`, `"edit":"deny"`, `"bash":"deny"`, `"webfetch":"deny"`,
		`"read":"deny"`, `"glob":"deny"`, `"grep":"deny"`, `"list":"deny"`, `"task":"deny"`,
		`"websearch":"deny"`, `"codesearch":"deny"`, `"external_directory":"deny"`, `"todowrite":"deny"`, `"mcp":{}`} {
		if !strings.Contains(DenyConfig, perm) {
			t.Errorf("deny config lacks %s", perm)
		}
	}
}

func TestConfineOverridesInheritedConfig(t *testing.T) {
	cmd := exec.Command("x")
	cmd.Env = []string{"OPENCODE_CONFIG_CONTENT={}", "OPENCODE_PERMISSION=allow", "HOME=/h"}
	confine(cmd, "/d")
	n := 0
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, "OPENCODE_CONFIG_CONTENT=") {
			n++
			if kv != "OPENCODE_CONFIG_CONTENT="+DenyConfig {
				t.Errorf("kept %q", kv)
			}
		}
		if kv == "OPENCODE_PERMISSION=allow" {
			t.Error("inherited permission kept")
		}
	}
	if n != 1 || cmd.Dir != "/d" || !strings.Contains(strings.Join(cmd.Env, " "), "HOME=/h") {
		t.Errorf("env %v dir %q", cmd.Env, cmd.Dir)
	}
}

// Audit run 2 (h-mcp): variables that point opencode at another config are
// dropped; what the login needs stays. The deny config is valid JSON.
func TestConfineDropsConfigSelectors(t *testing.T) {
	cmd := exec.Command("x")
	cmd.Env = []string{"OPENCODE_CONFIG=/evil.json", "OPENCODE_CONFIG_DIR=/evil", "XDG_CONFIG_HOME=/evil",
		"HOME=/h", "XDG_DATA_HOME=/data", "PATH=/bin"}
	confine(cmd, "/d")
	env := strings.Join(cmd.Env, "\n")
	for _, gone := range []string{"OPENCODE_CONFIG=", "OPENCODE_CONFIG_DIR=", "XDG_CONFIG_HOME="} {
		if strings.Contains("\n"+env, "\n"+gone) {
			t.Errorf("%s kept", gone)
		}
	}
	for _, kept := range []string{"HOME=/h", "XDG_DATA_HOME=/data", "PATH=/bin"} {
		if !strings.Contains(env, kept) {
			t.Errorf("%s dropped", kept)
		}
	}
	var cfg struct {
		Permission map[string]string `json:"permission"`
		MCP        map[string]any    `json:"mcp"`
	}
	if err := json.Unmarshal([]byte(DenyConfig), &cfg); err != nil || cfg.Permission["*"] != "deny" || cfg.MCP == nil || len(cfg.MCP) != 0 {
		t.Fatalf("deny config %s: %v", DenyConfig, err)
	}
	for k, v := range cfg.Permission {
		if v != "deny" {
			t.Errorf("%s = %s", k, v)
		}
	}
}

func TestRunDirIsPrivateWithGitMarker(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "run")
	dir, err := runDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{parent, dir} {
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v %v", p, fi.Mode(), err)
		}
	}
	if fi, err := os.Stat(filepath.Join(dir, ".git")); err != nil || !fi.IsDir() {
		t.Errorf(".git marker missing: %v", err)
	}
	// A parent that is a link is refused.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if _, err := runDir(link); err == nil {
		t.Error("a linked parent was accepted")
	}
}
