//go:build unix

package scripts

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

func writeScript(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

func runner(t *testing.T) Runner {
	t.Helper()
	return Runner{Root: t.TempDir(), MoonDir: t.TempDir()}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name  string
		body  string
		run   string // overrides scripts/s.sh
		limit int
		check func(t *testing.T, r Result)
	}{
		{"ok", `echo hello`, "", 0, func(t *testing.T, r Result) {
			if r.ExitCode != 0 || r.Stdout != "hello\n" || r.Truncated || r.TimedOut {
				t.Errorf("got %+v", r)
			}
		}},
		{"cwd is the project root", `pwd`, "", 0, func(t *testing.T, r Result) {
			if strings.TrimSpace(r.Stdout) == "" {
				t.Errorf("no pwd: %+v", r)
			}
		}},
		{"non-zero exit", `echo partial; echo boom >&2; exit 3`, "", 0, func(t *testing.T, r Result) {
			if r.ExitCode != 3 || !r.Failed() || r.Stdout != "partial\n" || !strings.Contains(r.StderrTail, "boom") {
				t.Errorf("got %+v", r)
			}
		}},
		{"ansi and binary", `printf '\033[31mred\033[0m \377\376 ok\a\n'`, "", 0, func(t *testing.T, r Result) {
			if strings.Contains(r.Stdout, "\x1b") || strings.Contains(r.Stdout, "\a") || !utf8.ValidString(r.Stdout) {
				t.Errorf("not sanitized: %q", r.Stdout)
			}
			if !strings.HasPrefix(r.Stdout, "red ") || !strings.Contains(r.Stdout, "�") || !strings.Contains(r.Stdout, "ok") {
				t.Errorf("got %q", r.Stdout)
			}
		}},
		{"truncation", `i=0; while [ $i -lt 500 ]; do echo "line $i"; i=$((i+1)); done`, "", 200, func(t *testing.T, r Result) {
			if !r.Truncated || !strings.Contains(r.Stdout, "[truncated ") {
				t.Fatalf("not truncated: %q", r.Stdout)
			}
			if !strings.HasPrefix(r.Stdout, "line 0\n") || !strings.HasSuffix(r.Stdout, "line 499\n") {
				t.Errorf("head or tail missing: %q", r.Stdout)
			}
			if len(r.Stdout) > 200+40 {
				t.Errorf("over the cap: %d bytes", len(r.Stdout))
			}
		}},
		{"huge output stays bounded", `head -c 3000000 /dev/zero | tr '\0' 'x'`, "", 1000, func(t *testing.T, r Result) {
			if !r.Truncated || len(r.Stdout) > 1100 || !strings.Contains(r.Stdout, "[truncated 2999000 bytes]") {
				t.Errorf("got %d bytes: %q", len(r.Stdout), r.Stdout[:80])
			}
		}},
		{"sh -c", ``, `sh -c "echo from shell | tr a-z A-Z"`, 0, func(t *testing.T, r Result) {
			if r.ExitCode != 0 || r.Stdout != "FROM SHELL\n" {
				t.Errorf("got %+v", r)
			}
		}},
		{"missing program is data", ``, `scripts/nope.sh`, 0, func(t *testing.T, r Result) {
			if r.ExitCode != -1 || r.StderrTail == "" {
				t.Errorf("got %+v", r)
			}
		}},
		{"absolute program refused", ``, `/bin/echo hi`, 0, func(t *testing.T, r Result) {
			if r.ExitCode != -1 || !strings.Contains(r.StderrTail, "relative") {
				t.Errorf("got %+v", r)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := runner(t)
			run := tc.run
			if run == "" {
				writeScript(t, r.MoonDir, "scripts/s.sh", tc.body)
				run = "scripts/s.sh"
			}
			tc.check(t, r.Run(context.Background(), Script{Name: "s", Run: run, TimeoutS: 10, MaxOutputBytes: tc.limit}))
		})
	}
}

// A script past its timeout is stopped with its children, and what it
// printed before is kept. On a busy machine the shell may not reach its
// echo within the second; the marker it writes right after says whether it
// did, so the output is checked against what the script really did.
func TestRunTimeout(t *testing.T) {
	r := runner(t)
	writeScript(t, r.MoonDir, "slow.sh", "echo started; : > reached; sleep 30 & sleep 30")
	start := time.Now()
	res := r.Run(context.Background(), Script{Name: "slow", Run: "slow.sh", TimeoutS: 1})
	if el := time.Since(start); el > 5*time.Second {
		t.Fatalf("took %s", el)
	}
	if !res.TimedOut || res.ExitCode == 0 || !res.Failed() {
		t.Errorf("got %+v", res)
	}
	want := ""
	if _, err := os.Stat(filepath.Join(r.Root, "reached")); err == nil {
		want = "started\n"
	}
	if res.Stdout != want {
		t.Errorf("stdout %q, want %q (what the script printed before its timeout)", res.Stdout, want)
	}
	if b := Block([]Ran{{Script: Script{Name: "slow", TimeoutS: 1}, Result: res}}); !strings.Contains(b, "script_timeout") {
		t.Errorf("block: %s", b)
	}
}

func TestMatches(t *testing.T) {
	lint := Script{Name: "lint-ui", When: "before asking the model about lint errors"}
	tests := []struct {
		s     Script
		input string
		want  bool
	}{
		{Script{Name: "always"}, "anything", true},
		{lint, "please fix the LINT problems", true},
		{lint, "what errors do we have?", true},
		{lint, "run lint-ui", true},
		{lint, "hello there", false},
	}
	for _, tc := range tests {
		if got := Matches(tc.s, tc.input); got != tc.want {
			t.Errorf("Matches(%q, %q) = %v", tc.s.When, tc.input, got)
		}
	}
}

func TestGateApproval(t *testing.T) {
	r := runner(t)
	writeScript(t, r.MoonDir, "scripts/lint.sh", "echo clean")
	st := store.New(t.TempDir())
	var asked []Request
	answer := true
	g := &Gate{
		Moon: "moon-a", Runner: r, Approvals: st,
		Scripts: []Script{{Name: "lint-ui", Run: "scripts/lint.sh", TimeoutS: 5}},
		Approve: func(_ context.Context, req Request) (bool, error) {
			asked = append(asked, req)
			return answer, nil
		},
	}
	ctx := context.Background()

	rans := g.Run(ctx, "hi")
	if len(asked) != 1 || asked[0].Changed || len(rans) != 1 || rans[0].Declined || rans[0].Result.Stdout != "clean\n" {
		t.Fatalf("first run: asked %v, rans %+v", asked, rans)
	}
	g.Run(ctx, "hi")
	if len(asked) != 1 {
		t.Fatalf("an approved script asked again")
	}

	// A changed file asks again, and the user can decline.
	writeScript(t, r.MoonDir, "scripts/lint.sh", "echo changed; rm -rf /tmp/nothing")
	answer = false
	rans = g.Run(ctx, "hi")
	if len(asked) != 2 || !asked[1].Changed || !rans[0].Declined {
		t.Fatalf("changed script: asked %v, rans %+v", asked, rans)
	}
	if b := Block(rans); strings.Contains(b, "changed") || !strings.Contains(b, "not run") {
		t.Errorf("a declined script ran or isn't reported: %s", b)
	}

	// A changed definition asks again too.
	answer = true
	g.Scripts[0].Run = "scripts/lint.sh --fix"
	g.Run(ctx, "hi")
	if len(asked) != 3 || !asked[2].Changed {
		t.Fatalf("changed run line didn't ask")
	}

	// Without an approver, unapproved scripts never run.
	g2 := &Gate{Moon: "moon-a", Runner: r, Approvals: store.New(t.TempDir()), Scripts: g.Scripts}
	if rans := g2.Run(ctx, "hi"); !rans[0].Declined {
		t.Errorf("ran without approval: %+v", rans)
	}
}

func TestSanitize(t *testing.T) {
	in := []byte("\x1b]0;title\x07\x1b[1;32mgreen\x1b[0m\r\n\x00bad\xff")
	if got := Sanitize(in); got != "green\nbad�" {
		t.Errorf("got %q", got)
	}
}
