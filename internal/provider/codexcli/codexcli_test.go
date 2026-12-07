package codexcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// TestHelperProcess plays the `codex` CLI: it saves the prompt it got on
// stdin, then replays a fixture.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("MOONS_HELPER") != "1" {
		return
	}
	in, _ := io.ReadAll(os.Stdin)
	if p := os.Getenv("MOONS_STDIN"); p != "" {
		_ = os.WriteFile(p, in, 0o600)
	}
	switch mode := os.Getenv("MOONS_MODE"); mode {
	case "logged-out":
		fmt.Fprintln(os.Stderr, "Error: Not logged in. Run `codex login`.")
		os.Exit(1)
	default:
		b, _ := os.ReadFile(mode)
		os.Stdout.Write(b)
		if strings.Contains(mode, "bad_model") {
			os.Exit(1)
		}
	}
	os.Exit(0)
}

func helper(t *testing.T, mode string, gotArgs *[]string, gotStdin *string) *Driver {
	if strings.HasPrefix(mode, "testdata/") { // codex runs in an empty temp folder
		abs, _ := filepath.Abs(mode)
		mode = abs
	}
	stdinFile := filepath.Join(t.TempDir(), "stdin")
	t.Cleanup(func() {
		if gotStdin != nil {
			b, _ := os.ReadFile(stdinFile)
			*gotStdin = string(b)
		}
	})
	return &Driver{
		LookPath: func(string) (string, error) { return "/fake/codex", nil },
		TempDir:  t.TempDir(),
		Command: func(_ string, args ...string) *exec.Cmd {
			if gotArgs != nil {
				*gotArgs = args
			}
			cmd := exec.Command(os.Args[0], "-test.run=TestHelperProcess")
			cmd.Env = append(os.Environ(), "MOONS_HELPER=1", "MOONS_MODE="+mode, "MOONS_STDIN="+stdinFile)
			return cmd
		},
	}
}

var req = provider.Request{System: "You are moon-o.", Model: "gpt-5.5", Messages: []provider.Message{{Role: "user", Text: "hi"}}}

type result struct {
	text     string
	usage    *provider.Usage
	done     bool
	warnings []string
	errors   []*provider.Error
}

func run(t *testing.T, d *Driver, r provider.Request) result {
	t.Helper()
	ch, err := d.Stream(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	var res result
	for e := range ch {
		switch e.Kind {
		case provider.EventTextDelta:
			res.text += e.Text
		case provider.EventUsage:
			res.usage = e.Usage
		case provider.EventDone:
			res.done = true
		case provider.EventWarning:
			res.warnings = append(res.warnings, e.Text)
		case provider.EventError:
			res.errors = append(res.errors, e.Err)
		}
	}
	return res
}

// testdata/hello.ndjson is a real codex-cli 0.174.0 recording.
func TestRealRecording(t *testing.T) {
	var args []string
	var stdin string
	t.Run("stream", func(t *testing.T) {
		r := run(t, helper(t, "testdata/hello.ndjson", &args, &stdin), req)
		if r.text != "hello from codex.\nHi again." || !r.done || len(r.errors) > 0 {
			t.Fatalf("%+v", r)
		}
		if u := r.usage; u == nil || u.In != 25983 || u.Cached != 14976 || u.Out != 12 {
			t.Errorf("usage %+v", r.usage)
		}
	})
	joined := strings.Join(args, " ")
	for _, want := range []string{"exec --json", "--skip-git-repo-check", "--ephemeral", "-s read-only", "-m gpt-5.5"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args miss %q: %v", want, args)
		}
	}
	if args[len(args)-1] != "-" {
		t.Errorf("the prompt must come on stdin: %v", args)
	}
	if strings.Contains(joined, "hi") || strings.Contains(joined, "moon-o") {
		t.Errorf("the prompt leaked into argv: %v", args)
	}
	for _, never := range []string{"dangerously", "bypass", "approval_policy", "danger-full-access", "workspace-write"} {
		if strings.Contains(joined, never) {
			t.Errorf("never loosen codex's sandbox or approvals (%s): %v", never, args)
		}
	}
	if !strings.HasPrefix(stdin, "<system>\nYou are moon-o.\n</system>") || !strings.HasSuffix(strings.TrimSpace(stdin), "hi") {
		t.Errorf("stdin %q", stdin)
	}
}

// testdata/tool.ndjson is hand-written in the recorded format: reasoning and
// commands are not shown, and several messages are kept apart.
func TestOnlyAgentMessagesAreShown(t *testing.T) {
	r := run(t, helper(t, "testdata/tool.ndjson", nil, nil), req)
	if r.text != "First part.\n\nSecond part." || !r.done || r.usage.Out != 10 || r.usage.Cached != 40 {
		t.Errorf("%+v", r)
	}
}

// testdata/bad_model.ndjson is a real recording of an unknown model.
func TestErrors(t *testing.T) {
	r := run(t, helper(t, "testdata/bad_model.ndjson", nil, nil), req)
	if r.done || len(r.errors) != 1 || !strings.Contains(r.errors[0].Message, "not supported") {
		t.Errorf("bad model: %+v", r)
	}
	if len(r.warnings) != 1 || !strings.Contains(r.warnings[0], "metadata") {
		t.Errorf("the model notice is a warning: %+v", r.warnings)
	}
	r = run(t, helper(t, "testdata/truncated.ndjson", nil, nil), req)
	if r.done || len(r.errors) == 0 {
		t.Errorf("truncated: %+v", r)
	}
	r = run(t, helper(t, "logged-out", nil, nil), req)
	if r.done || len(r.errors) == 0 || r.errors[0].Code != provider.CodeNotLoggedIn {
		t.Errorf("logged out: %+v", r)
	}
	if _, err := helper(t, "logged-out", nil, nil).Stream(context.Background(), provider.Request{}); err == nil {
		t.Error("no messages must fail")
	}
	d := helper(t, "testdata/hello.ndjson", nil, nil)
	d.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	var pe *provider.Error
	if _, err := d.Stream(context.Background(), req); !errors.As(err, &pe) || pe.Code != provider.CodeNotInstalled {
		t.Errorf("missing: %v", err)
	}
}

func TestClassify(t *testing.T) {
	cases := map[string]provider.Code{
		"You've hit your usage limit.":      provider.CodeQuotaExceeded,
		"429 Too Many Requests: rate limit": provider.CodeRateLimited,
		"401 Unauthorized":                  provider.CodeNotLoggedIn,
		"stream disconnected":               provider.CodeUnavailable,
	}
	for msg, want := range cases {
		if got := classify(msg); got != want {
			t.Errorf("classify(%q) = %s, want %s", msg, got, want)
		}
	}
}

func TestMCPServers(t *testing.T) {
	var args []string
	r := req
	r.MCP = []provider.MCPServer{{Name: "fs", Command: "npx", Args: []string{"-y", `a"b`}, Env: map[string]string{"B": "2", "A": "1"}}}
	run(t, helper(t, "testdata/hello.ndjson", &args, nil), r)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		`-c mcp_servers."fs".command="npx"`,
		`-c mcp_servers."fs".args=["-y","a\"b"]`,
		`-c mcp_servers."fs".env={"A"="1","B"="2"}`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("args miss %s: %v", want, args)
		}
	}
}

func TestCheck(t *testing.T) {
	runner := func(status string, err error) func(context.Context, string, ...string) ([]byte, error) {
		return func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if args[0] == "--version" {
				return []byte("codex-cli 0.174.0\n"), nil
			}
			return []byte(status), err
		}
	}
	d := &Driver{LookPath: func(string) (string, error) { return "/fake/codex", nil }, Run: runner("Logged in using ChatGPT\n", nil)}
	st, _ := d.Check(context.Background())
	if !st.Connected() || st.Version != "0.174.0" || st.Plan != "ChatGPT" || st.Mode != provider.ModeSubscription || !strings.Contains(st.Hint, "whole") {
		t.Errorf("%+v", st)
	}
	d.Run = runner("Not logged in\n", errors.New("exit 1"))
	if st, _ := d.Check(context.Background()); st.State != provider.StateNotLoggedIn || !strings.Contains(st.Hint, "codex login") {
		t.Errorf("logged out: %+v", st)
	}
	d.Run = runner("Not logged in\n", nil)
	if st, _ := d.Check(context.Background()); st.State != provider.StateNotLoggedIn {
		t.Errorf("logged out, exit 0: %+v", st)
	}
	d.Run = runner("", nil) // codex 0.174: the status goes to stderr
	if st, _ := d.Check(context.Background()); !st.Connected() || st.Plan != "" {
		t.Errorf("logged in, empty stdout: %+v", st)
	}
	d.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	if st, _ := d.Check(context.Background()); st.State != provider.StateNotInstalled || !strings.Contains(st.Hint, "codex") {
		t.Errorf("missing: %+v", st)
	}
}
