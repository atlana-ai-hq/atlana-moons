package grokcli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

func TestCheck(t *testing.T) {
	cases := []struct {
		name      string
		installed bool
		out       string
		err       error
		want      provider.State
		version   string
	}{
		{name: "missing", want: provider.StateNotInstalled},
		{name: "connected", installed: true, out: "grok 1.0.97 (945b2101f8a1) [stable]\n", want: provider.StateConnected, version: "1.0.97"},
		{name: "version fails", installed: true, err: errors.New("exit status 1"), want: provider.StateError},
		{name: "garbage", installed: true, out: "hello", want: provider.StateError},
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
				Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
					calls = append(calls, name+" "+strings.Join(args, " "))
					return []byte(c.out), c.err
				},
			}
			st, err := d.Check(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if st.State != c.want || st.Version != c.version {
				t.Fatalf("status %+v, want %s %s", st, c.want, c.version)
			}
			if st.Provider != "grok" || st.Driver != "grok-cli" || st.Mode != provider.ModeSubscription {
				t.Errorf("identity %+v", st)
			}
			if c.installed && !slices.Equal(calls, []string{"/fake/grok --version"}) {
				t.Errorf("Check must only ask for the version, ran %v", calls)
			}
		})
	}
}

// TestHelperProcess plays the `grok` CLI.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("MOONS_HELPER") != "1" {
		return
	}
	args := os.Args
	for i, a := range args {
		if a == "--prompt-file" {
			b, err := os.ReadFile(args[i+1])
			if err != nil || len(b) == 0 {
				fmt.Fprintln(os.Stderr, "no prompt file")
				os.Exit(9)
			}
		}
	}
	// The driver runs the CLI in an empty folder.
	if ents, err := os.ReadDir("."); err != nil || len(ents) > 0 {
		os.Stderr.WriteString("working folder not empty")
		os.Exit(8)
	}
	switch mode := os.Getenv("MOONS_MODE"); mode {
	case "hang":
		fmt.Println(`{"type":"content_block_delta","delta":{"type":"text_delta","text":"thinking"}}`)
		time.Sleep(60 * time.Second)
	case "logged-out":
		fmt.Fprintln(os.Stderr, "Error: not logged in. Run `grok login`.")
		os.Exit(1)
	default:
		b, _ := os.ReadFile(mode)
		os.Stdout.Write(b)
	}
	os.Exit(0)
}

func helper(t *testing.T, mode string, gotArgs *[]string) *Driver {
	if abs, err := filepath.Abs(mode); err == nil && strings.HasPrefix(mode, "testdata/") {
		mode = abs
	}
	return &Driver{
		LookPath: func(string) (string, error) { return "/fake/grok", nil },
		TempDir:  t.TempDir(),
		Command: func(_ string, args ...string) *exec.Cmd {
			if gotArgs != nil {
				*gotArgs = args
			}
			cmd := exec.Command(os.Args[0], append([]string{"-test.run=TestHelperProcess", "--"}, args...)...)
			cmd.Env = append(os.Environ(), "MOONS_HELPER=1", "MOONS_MODE="+mode)
			return cmd
		},
	}
}

var req = provider.Request{System: "You are moon-g.", Model: "grok-4", Messages: []provider.Message{{Role: "user", Text: "hi"}}}

type result struct {
	text   string
	usage  *provider.Usage
	done   bool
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
			r.done = true
		case provider.EventError:
			r.errors = append(r.errors, e.Err)
		}
	}
	return r
}

func TestStreamNormal(t *testing.T) {
	var args []string
	d := helper(t, "testdata/normal.jsonl", &args)
	r := run(t, d)
	if r.text != "Hello from Grok." || !r.done || len(r.errors) > 0 {
		t.Fatalf("%+v", r)
	}
	if r.usage == nil || r.usage.In != 160 || r.usage.Out != 6 || r.usage.Cached != 40 {
		t.Errorf("usage %+v", r.usage)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--output-format streaming-messages-json", "--include-partial-messages", "--prompt-file", "--system-prompt-file", "-m grok-4", "--no-memory"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args %q lack %q", joined, want)
		}
	}
	if strings.Contains(joined, "hi") && !strings.Contains(joined, "prompt") {
		t.Error("the prompt must not be in argv")
	}
	for _, a := range args {
		if a == "hi" || a == req.System {
			t.Errorf("prompt text in argv: %q", a)
		}
	}
	// Prompt files are removed once the CLI exits.
	if left, _ := filepath.Glob(filepath.Join(d.TempDir, "*")); len(left) > 0 {
		t.Errorf("temp files left: %v", left)
	}
}

func TestStreamWholeMessage(t *testing.T) {
	r := run(t, helper(t, "testdata/whole.jsonl", nil))
	if r.text != "Whole reply." || !r.done || r.usage == nil || r.usage.Out != 3 || r.usage.In != 30 || r.usage.Cached != 20 {
		t.Fatalf("%+v %+v", r, r.usage)
	}
}

func TestStreamError(t *testing.T) {
	r := run(t, helper(t, "testdata/error.jsonl", nil))
	if r.done || len(r.errors) != 1 || r.errors[0].Code != provider.CodeRateLimited {
		t.Fatalf("%+v", r)
	}
}

func TestStreamUnknownEvent(t *testing.T) {
	r := run(t, helper(t, "testdata/unknown.jsonl", nil))
	if r.text != "ok" || !r.done {
		t.Fatalf("%+v", r)
	}
	if len(r.errors) != 1 || r.errors[0].Code != provider.CodeStreamParse || !strings.Contains(r.errors[0].Message, "not json") {
		t.Errorf("only the non-JSON line is a parse error: %+v", r.errors)
	}
}

func TestStreamTruncated(t *testing.T) {
	r := run(t, helper(t, "testdata/truncated.jsonl", nil))
	if r.done || len(r.errors) != 1 || r.errors[0].Code != provider.CodeStreamParse {
		t.Fatalf("%+v", r)
	}
}

func TestStreamLoggedOut(t *testing.T) {
	r := run(t, helper(t, "logged-out", nil))
	if len(r.errors) != 1 || r.errors[0].Code != provider.CodeNotLoggedIn {
		t.Fatalf("%+v", r.errors)
	}
}

func TestStreamCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := helper(t, "hang", nil).Stream(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	<-ch
	cancel()
	done := make(chan struct{})
	go func() {
		for e := range ch {
			if e.Kind == provider.EventError {
				t.Errorf("cancel must not send an error: %v", e.Err)
			}
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("stream did not stop after cancel")
	}
}

func TestStreamNoMessages(t *testing.T) {
	if _, err := helper(t, "x", nil).Stream(context.Background(), provider.Request{}); err == nil {
		t.Error("want an error")
	}
}

// Recorded from grok 1.0.97 (ids and paths removed): events come wrapped in
// stream_event, with system, assistant and result lines around them.
func TestParseRealOutput(t *testing.T) {
	for _, c := range []struct{ file, want string }{
		{"testdata/real.jsonl", "PELICAN"},
		{"testdata/real_server_tools.jsonl", "I don"},
	} {
		f, err := os.Open(c.file)
		if err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		var usage *provider.Usage
		var bad []string
		ended := parse(f, func(e provider.Event) {
			switch e.Kind {
			case provider.EventTextDelta:
				text.WriteString(e.Text)
			case provider.EventUsage, provider.EventDone:
				if e.Usage != nil {
					usage = e.Usage
				}
			case provider.EventError:
				bad = append(bad, e.Err.Message)
			}
		})
		f.Close()
		if !ended || !strings.HasPrefix(text.String(), c.want) || len(bad) > 0 || usage == nil || usage.Out == 0 || usage.CostUSD == 0 {
			t.Errorf("%s: ended %v text %q errors %v usage %+v", c.file, ended, text.String(), bad, usage)
		}
	}
}

func TestStreamArgsTurnToolsOff(t *testing.T) {
	got := strings.Join(streamArgs(provider.Request{}, "p", ""), " ")
	for _, want := range []string{"--permission-mode dontAsk", "--disallowed-tools run_terminal_command,", ",write"} {
		if !strings.Contains(got, want) {
			t.Errorf("args lack %q: %s", want, got)
		}
	}
	if strings.Contains(got, "bypassPermissions") {
		t.Error("never bypass permissions")
	}
}

func TestStreamRunsInEmptyFolder(t *testing.T) {
	var cmd *exec.Cmd
	d := helper(t, "testdata/normal.jsonl", nil)
	inner := d.Command
	d.Command = func(name string, args ...string) *exec.Cmd {
		cmd = inner(name, args...)
		return cmd
	}
	if r := run(t, d); len(r.errors) > 0 {
		t.Fatalf("%+v", r.errors[0])
	}
	if cmd.Dir == "" || !strings.HasPrefix(cmd.Dir, d.TempDir) {
		t.Errorf("dir %q not under %q", cmd.Dir, d.TempDir)
	}
}
