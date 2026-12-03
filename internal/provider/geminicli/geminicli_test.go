package geminicli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// TestHelperProcess plays the `agy` CLI.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("MOONS_HELPER") != "1" {
		return
	}
	switch mode := os.Getenv("MOONS_MODE"); mode {
	case "logged-out":
		fmt.Fprintln(os.Stderr, "Error: please sign in first")
		os.Exit(1)
	default:
		b, _ := os.ReadFile(mode)
		os.Stdout.Write(b)
	}
	os.Exit(0)
}

func helper(t *testing.T, mode string, gotArgs *[]string, _ *string) *Driver {
	if strings.HasPrefix(mode, "testdata/") { // agy runs in an empty temp folder
		abs, _ := filepath.Abs(mode)
		mode = abs
	}
	return &Driver{
		LookPath: func(string) (string, error) { return "/fake/agy", nil },
		TempDir:  t.TempDir(),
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

var req = provider.Request{System: "You are moon-g.", Model: "gemini-4-neon-low", Messages: []provider.Message{{Role: "user", Text: "hi"}}}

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

// testdata/pong.ndjson is a real agy 1.5.20 recording.
func TestRealRecording(t *testing.T) {
	var args []string
	r := run(t, helper(t, "testdata/pong.ndjson", &args, nil))
	if r.text != "pong\n" || !r.done || len(r.errors) > 0 || r.usage == nil || r.usage.In != 20451 || r.usage.Out != 42 {
		t.Fatalf("%+v", r)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--output-format stream-json", "--mode plan", "--sandbox", "--model gemini-4-neon-low"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args miss %q: %v", want, args)
		}
	}
	last := args[len(args)-1]
	if !strings.HasPrefix(last, "-p=<system>\nYou are moon-g.\n</system>") || !strings.HasSuffix(last, "hi") {
		t.Errorf("prompt arg %q", last)
	}
	if strings.Contains(joined, "dangerously") {
		t.Error("never skip agy's permissions")
	}
}

func TestOnlyAgentTextIsShown(t *testing.T) {
	if r := run(t, helper(t, "testdata/tool.ndjson", nil, nil)); r.text != "done" || !r.done {
		t.Errorf("%+v", r)
	}
	if r := run(t, helper(t, "testdata/whole.ndjson", nil, nil)); r.text != "whole reply" || !r.done || r.usage.Cached != 4 {
		t.Errorf("whole: %+v", r)
	}
}

func TestErrors(t *testing.T) {
	r := run(t, helper(t, "testdata/error.ndjson", nil, nil))
	if r.done || len(r.errors) != 1 || r.errors[0].Code != provider.CodeRateLimited || !strings.Contains(r.errors[0].Message, "quota") {
		t.Errorf("error result: %+v", r)
	}
	r = run(t, helper(t, "testdata/truncated.ndjson", nil, nil))
	if r.done || len(r.errors) == 0 {
		t.Errorf("truncated: %+v", r)
	}
	r = run(t, helper(t, "logged-out", nil, nil))
	if r.done || len(r.errors) == 0 || r.errors[0].Code != provider.CodeNotLoggedIn {
		t.Errorf("logged out: %+v", r)
	}
	d := helper(t, "testdata/pong.ndjson", nil, nil)
	_, err := d.Stream(context.Background(), provider.Request{Messages: []provider.Message{{Role: "user", Text: strings.Repeat("x", MaxPrompt+1)}}})
	var pe *provider.Error
	if !errors.As(err, &pe) || !strings.Contains(pe.Message, "too long") {
		t.Errorf("long prompt: %v", err)
	}
}

func TestCheck(t *testing.T) {
	runner := func(models string, err error) func(context.Context, string, ...string) ([]byte, error) {
		return func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if args[0] == "--version" {
				return []byte("1.5.20\n"), nil
			}
			return []byte(models), err
		}
	}
	d := &Driver{LookPath: func(string) (string, error) { return "/fake/agy", nil }, Run: runner("gemini-4-neon-low\tGemini 4 Neon (Low)\n", nil)}
	if st, _ := d.Check(context.Background()); !st.Connected() || st.Version != "1.5.20" {
		t.Errorf("%+v", st)
	}
	d.Run = runner("", errors.New("exit 1"))
	if st, _ := d.Check(context.Background()); st.State != provider.StateNotLoggedIn {
		t.Errorf("logged out: %+v", st)
	}
	d.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	if st, _ := d.Check(context.Background()); st.State != provider.StateNotInstalled || !strings.Contains(st.Hint, "agy") {
		t.Errorf("missing: %+v", st)
	}
}
