package claudecli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// TestHelperProcess plays the `claude` CLI: it replays a fixture, or hangs
// with a child process so cancellation can be checked.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("MOONS_HELPER") != "1" {
		return
	}
	_, _ = io.ReadAll(os.Stdin)
	switch mode := os.Getenv("MOONS_MODE"); mode {
	case "hang":
		child := exec.Command("sleep", "60")
		_ = child.Start()
		_ = os.WriteFile(os.Getenv("MOONS_PIDFILE"), []byte(strconv.Itoa(child.Process.Pid)), 0o600)
		fmt.Println(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"thinking"}}}`)
		time.Sleep(60 * time.Second)
	case "crash":
		fmt.Fprintln(os.Stderr, "boom")
		os.Exit(2)
	default:
		b, _ := os.ReadFile(mode)
		os.Stdout.Write(b)
	}
	os.Exit(0)
}

func helperDriver(t *testing.T, mode string, gotArgs *[]string) *Driver {
	return &Driver{
		LookPath: func(string) (string, error) { return "/fake/claude", nil },
		Command: func(_ string, args ...string) *exec.Cmd {
			if gotArgs != nil {
				*gotArgs = args
			}
			cmd := exec.Command(os.Args[0], "-test.run=TestHelperProcess")
			cmd.Env = append(os.Environ(), "MOONS_HELPER=1", "MOONS_MODE="+mode,
				"MOONS_PIDFILE="+filepath.Join(t.TempDir(), "pid"))
			return cmd
		},
	}
}

func collect(ch <-chan provider.Event) []provider.Event {
	var out []provider.Event
	for e := range ch {
		out = append(out, e)
	}
	return out
}

var req = provider.Request{System: "You are moon-a.", Messages: []provider.Message{{Role: "user", Text: "hi"}}}

func TestStreamNormal(t *testing.T) {
	var args []string
	ch, err := helperDriver(t, "testdata/normal.jsonl", &args).Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	ev := collect(ch)
	var text string
	var usage *provider.Usage
	done := false
	for _, e := range ev {
		switch e.Kind {
		case provider.EventTextDelta:
			text += e.Text
		case provider.EventUsage:
			usage = e.Usage
		case provider.EventDone:
			done = true
		case provider.EventError:
			t.Errorf("unexpected error %v", e.Err)
		}
	}
	if text != "Hello there, friend!" || !done {
		t.Errorf("text %q done %v", text, done)
	}
	if usage == nil || usage.In != 616 || usage.Out != 10 || usage.CostUSD == 0 {
		t.Errorf("usage %+v", usage)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--output-format stream-json", "--include-partial-messages", "--strict-mcp-config", "--system-prompt You are moon-a."} {
		if !strings.Contains(joined, want) {
			t.Errorf("args lack %q: %v", want, args)
		}
	}
}

func TestStreamErrorResult(t *testing.T) {
	ch, _ := helperDriver(t, "testdata/error.jsonl", nil).Stream(context.Background(), req)
	ev := collect(ch)
	last := ev[len(ev)-1]
	if last.Kind != provider.EventError || last.Err.Code != provider.CodeRateLimited {
		t.Errorf("want rate_limited, got %+v", last)
	}
}

func TestStreamUnknownLine(t *testing.T) {
	ch, _ := helperDriver(t, "testdata/unknown.jsonl", nil).Stream(context.Background(), req)
	var parseErr, done bool
	for _, e := range collect(ch) {
		if e.Kind == provider.EventError && e.Err.Code == provider.CodeStreamParse {
			parseErr = true
		}
		if e.Kind == provider.EventDone {
			done = true
		}
	}
	if !parseErr || !done {
		t.Errorf("want a parse error and then done: parseErr %v done %v", parseErr, done)
	}
}

func TestStreamCrash(t *testing.T) {
	ch, _ := helperDriver(t, "crash", nil).Stream(context.Background(), req)
	ev := collect(ch)
	if len(ev) == 0 || ev[len(ev)-1].Err == nil || ev[len(ev)-1].Err.Code != provider.CodeUnavailable || !strings.Contains(ev[len(ev)-1].Err.Message, "boom") {
		t.Errorf("want provider_unavailable with stderr, got %+v", ev)
	}
}

func TestStreamCancelKillsTheGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process groups are Unix only")
	}
	d := helperDriver(t, "hang", nil)
	var pidfile string
	inner := d.Command
	d.Command = func(name string, args ...string) *exec.Cmd {
		cmd := inner(name, args...)
		for _, e := range cmd.Env {
			if strings.HasPrefix(e, "MOONS_PIDFILE=") {
				pidfile = strings.TrimPrefix(e, "MOONS_PIDFILE=")
			}
		}
		return cmd
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := d.Stream(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if e := <-ch; e.Kind != provider.EventTextDelta {
		t.Fatalf("first event %+v", e)
	}
	start := time.Now()
	cancel()
	for e := range ch {
		if e.Kind == provider.EventError {
			t.Errorf("a cancel must not report an error: %v", e.Err)
		}
	}
	if time.Since(start) > KillGrace+2*time.Second {
		t.Errorf("cancel took %v", time.Since(start))
	}
	b, err := os.ReadFile(pidfile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(string(b))
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("child %d still running after cancel", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestPrompt(t *testing.T) {
	if got := prompt([]provider.Message{{Role: "user", Text: "hi"}}); got != "hi" {
		t.Errorf("single message: %q", got)
	}
	got := prompt([]provider.Message{{Role: "user", Text: "a"}, {Role: "assistant", Text: "b"}, {Role: "user", Text: "c"}})
	if !strings.Contains(got, "<user>\na\n</user>") || !strings.Contains(got, "<assistant>\nb\n</assistant>") || !strings.HasSuffix(got, "c") {
		t.Errorf("transcript: %q", got)
	}
}
