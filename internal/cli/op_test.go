//go:build unix

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/ops"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

// counting is a provider that counts every use of it.
type counting struct {
	quiet
	calls *atomic.Int32
}

func (c counting) Check(ctx context.Context) (provider.Status, error) {
	c.calls.Add(1)
	return c.quiet.Check(ctx)
}

func (c counting) Stream(ctx context.Context, r provider.Request) (<-chan provider.Event, error) {
	c.calls.Add(1)
	return c.quiet.Stream(ctx, r)
}

type opProject struct {
	t     *testing.T
	app   *App
	dir   string // the moon folder
	calls atomic.Int32
	asked int
	yes   bool
}

// newOpProject has a moon "dev" with the scripts given as YAML; every script
// file is a copy of body.
func newOpProject(t *testing.T, extra, scriptsYAML string, files map[string]string) *opProject {
	t.Helper()
	p := &opProject{t: t, yes: true}
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LogDir: t.TempDir(), Getenv: os.Getenv}
	p.dir = filepath.Join(env.Cwd, ".moons", "moons", "dev")
	put(t, p.dir, map[string]string{"moon.yaml": moonFile("dev", "sonnet") + extra + "scripts:\n" + scriptsYAML})
	put(t, p.dir, files)
	for f := range files {
		if err := os.Chmod(filepath.Join(p.dir, f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p.app = &App{Env: env, Drivers: []provider.Driver{counting{calls: &p.calls}}}
	return p
}

func (p *opProject) approve(context.Context, scripts.Request) (bool, error) {
	p.asked++
	return p.yes, nil
}

func (p *opProject) run(ctx context.Context, approve scripts.Approver, script string, allow ...ops.Capability) ops.Result {
	p.t.Helper()
	d, err := p.app.dispatcher(slog.New(slog.DiscardHandler), approve)
	if err != nil {
		p.t.Fatal(err)
	}
	in, _ := json.Marshal(map[string]string{"moon": "dev", "script": script})
	r := d.Run(ctx, ops.Request{Operation: "script.run", Input: in, Allow: append(allow, ops.Read)})
	if n := p.calls.Load(); n != 0 {
		p.t.Fatalf("%d provider calls", n)
	}
	return r
}

func (p *opProject) want(r ops.Result, st ops.Status, code string) ops.ScriptOutput {
	p.t.Helper()
	got := ""
	if r.Error != nil {
		got = r.Error.Code
	}
	if r.Status != st || got != code {
		p.t.Fatalf("%s %q %+v, want %s %q", r.Status, got, r.Error, st, code)
	}
	var out ops.ScriptOutput
	if raw, ok := r.Output.(json.RawMessage); ok {
		if err := json.Unmarshal(raw, &out); err != nil {
			p.t.Fatal(err)
		}
	}
	return out
}

const readOnlyCheck = "  - {name: check, run: scripts/check.sh, read_only: true}\n"

func TestOpScriptRun(t *testing.T) {
	p := newOpProject(t, "", readOnlyCheck+"  - {name: check-all, run: scripts/all.sh, when: check, read_only: true}\n", map[string]string{
		"scripts/check.sh": "#!/bin/sh\npwd\n",
		"scripts/all.sh":   "#!/bin/sh\ntouch ran-all\n",
	})
	ctx := context.Background()

	p.want(p.run(ctx, nil, "check"), ops.Blocked, ops.CodeApprovalRequired)
	p.yes = false
	p.want(p.run(ctx, p.approve, "check"), ops.Denied, ops.CodeApprovalDeclined)
	p.yes = true
	r := p.run(ctx, p.approve, "check")
	out := p.want(r, ops.Success, "")
	real, _ := filepath.EvalSymlinks(p.app.Env.Cwd)
	if strings.TrimSpace(out.Stdout) != real || r.ExitCode == nil || *r.ExitCode != 0 {
		t.Errorf("%+v %+v", r, out)
	}
	// The stored approval is the one the moon's turns use: nobody is asked.
	p.want(p.run(ctx, nil, "check"), ops.Success, "")
	if p.asked != 2 {
		t.Errorf("asked %d times", p.asked)
	}
	// Only the named script ran, though `when` of the other matches its name.
	if _, err := os.Stat(filepath.Join(p.app.Env.Cwd, "ran-all")); err == nil {
		t.Error("another script ran too")
	}
	// A changed file asks again.
	put(t, p.dir, map[string]string{"scripts/check.sh": "#!/bin/sh\necho changed\n"})
	p.want(p.run(ctx, nil, "check"), ops.Blocked, ops.CodeApprovalRequired)
	p.want(p.run(ctx, p.approve, "nope"), ops.Blocked, ops.CodeScriptNotFound)
}

func TestOpScriptPolicy(t *testing.T) {
	files := map[string]string{"scripts/w.sh": "#!/bin/sh\ntouch wrote\n"}
	yaml := "  - {name: w, run: scripts/w.sh}\n"
	ctx := context.Background()

	p := newOpProject(t, "", yaml, files)
	p.want(p.run(ctx, p.approve, "w"), ops.Denied, ops.CodeCapabilityDenied)
	p.want(p.run(ctx, p.approve, "w", ops.Write), ops.Success, "")
	if code, _, _ := run(p.app.Env, "pause", "dev"); code != ExitOK {
		t.Fatal("pause")
	}
	p.want(p.run(ctx, p.approve, "w", ops.Write), ops.Blocked, ops.CodeMoonPaused)

	// The role wins over what the caller allows, and nobody is asked.
	p = newOpProject(t, "role: watcher\n", yaml, files)
	p.want(p.run(ctx, p.approve, "w", ops.Write), ops.Denied, ops.CodeRoleDenied)
	if _, err := os.Stat(filepath.Join(p.app.Env.Cwd, "wrote")); err == nil || p.asked != 0 {
		t.Errorf("wrote (%v) or asked (%d)", err, p.asked)
	}
}

func TestOpScriptEscapes(t *testing.T) {
	ctx := context.Background()
	outside := filepath.Join(t.TempDir(), "evil.sh")
	if err := os.WriteFile(outside, []byte("#!/bin/sh\necho evil\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := newOpProject(t, "", readOnlyCheck, map[string]string{"scripts/check.sh": "#!/bin/sh\necho ok\n"})
	if err := os.Symlink(outside, filepath.Join(p.dir, "link.sh")); err != nil {
		t.Fatal(err)
	}
	p.want(p.run(ctx, p.approve, "check"), ops.Denied, ops.CodeScriptUnsafe)

	p = newOpProject(t, "", "  - {name: check, run: ../../../x.sh, read_only: true}\n", nil)
	p.want(p.run(ctx, p.approve, "check"), ops.Blocked, ops.CodeMoonInvalid)
	if p.asked != 0 {
		t.Error("asked about an unsafe script")
	}
}

func TestOpScriptEndings(t *testing.T) {
	leak := "sk-ant-" + "api03-" + "Zk3Qw9Lr7Tn2Vb8Xc4Mj6Hp1Sd5Gf0Ya"
	p := newOpProject(t, "", `  - {name: fails, run: scripts/fails.sh, read_only: true}
  - {name: slow, run: scripts/slow.sh, read_only: true, timeout_s: 1}
  - {name: slower, run: scripts/slow.sh, read_only: true}
  - {name: nointerp, run: scripts/nointerp.sh, read_only: true}
  - {name: big, run: scripts/big.sh, read_only: true, max_output_bytes: 256}
  - {name: leaks, run: scripts/leaks.sh, read_only: true}
`, map[string]string{
		"scripts/fails.sh":    "#!/bin/sh\necho partial\necho boom >&2\nexit 3\n",
		"scripts/slow.sh":     "#!/bin/sh\nsleep 30\n",
		"scripts/nointerp.sh": "#!/no/such/interpreter\n",
		"scripts/big.sh":      "#!/bin/sh\nhead -c 5000 /dev/zero | tr '\\0' x\n",
		"scripts/leaks.sh":    "#!/bin/sh\necho " + leak + "\n",
	})
	ctx := context.Background()

	r := p.run(ctx, p.approve, "fails")
	out := p.want(r, ops.Failed, ops.CodeScriptFailed)
	if out.Stdout != "partial\n" || out.StderrTail != "boom\n" || r.ExitCode == nil || *r.ExitCode != 3 {
		t.Errorf("%+v %+v", r, out)
	}
	p.want(p.run(ctx, p.approve, "slow"), ops.TimedOut, ops.CodeTimedOut)

	cctx, cancel := context.WithCancel(ctx)
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	p.want(p.run(cctx, p.approve, "slower"), ops.Cancelled, ops.CodeCancelled)
	if time.Since(start) > 10*time.Second {
		t.Error("the cancel didn't reach the script")
	}

	p.want(p.run(ctx, p.approve, "nointerp"), ops.Blocked, ops.CodeMissingDependency)
	if r := p.run(ctx, p.approve, "big"); r.Status != ops.Success || !r.Truncated {
		t.Errorf("%+v", r)
	}
	out = p.want(p.run(ctx, p.approve, "leaks"), ops.Success, "")
	if strings.Contains(out.Stdout, leak) || !out.Redacted {
		t.Errorf("the secret is in the output: %+v", out)
	}
}

// The command, on the moon files shipped before operations existed.
func TestOpCommand(t *testing.T) {
	examples, err := filepath.Abs(filepath.Join("..", "..", "examples"))
	if err != nil {
		t.Fatal(err)
	}
	env := Env{GlobalDir: examples, Cwd: t.TempDir(), DataDir: t.TempDir(), ConfigDir: t.TempDir()}
	expect := func(code int, text string, args ...string) {
		t.Helper()
		got, out, errOut := run(env, args...)
		if got != code || !strings.Contains(out+errOut, text) {
			t.Errorf("%v: exit %d, want %d with %q\n%s%s", args, got, code, text, out, errOut)
		}
	}
	expect(ExitOK, "script.run", "op", "list")
	expect(ExitOK, `"id": "project.validate"`, "op", "list", "--json")
	expect(ExitOK, `"status": "success"`, "op", "run", "project.validate", "--json")
	expect(ExitOK, "moon-a-ui", "op", "run", "project.validate")
	// No terminal, so an unapproved script waits for a person.
	expect(ExitInvalid, ops.CodeApprovalRequired, "op", "run", "script.run", "--input", `{"moon":"moon-a-ui","script":"lint-ui"}`)
	expect(ExitInvalid, ops.CodeInvalidInput, "op", "run", "script.run", "--input", `{"moon":"moon-a-ui","script":"lint-ui","cwd":"/"}`)
	expect(ExitInvalid, ops.CodeUnknownOperation, "op", "run", "shell.exec", "--input", `{"cmd":"ls"}`)
	expect(ExitInvalid, `unknown capability "root"`, "op", "run", "script.run", "--allow", "root")
	expect(ExitInvalid, "usage", "op")
	expect(ExitInvalid, "usage", "op", "run")

	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{"moons/bad/moon.yaml": "apiVersion: moons/v1\nname: bad\n"})
	expect(ExitError, ops.CodeProjectInvalid, "op", "run", "project.validate")
}

func TestOpAsk(t *testing.T) {
	for answer, yes := range map[string]bool{"yes\n": true, "SIM\n": true, "y\n": false, "\n": false, "no\n": false} {
		var out bytes.Buffer
		got, err := askOn(strings.NewReader(answer), &out)(context.Background(), scripts.Request{Moon: "dev", Script: scripts.Script{Name: "s", Run: "scripts/s.sh \x1b[31m"}})
		if err != nil || got != yes || strings.Contains(out.String(), "\x1b") {
			t.Errorf("%q: %v %v %q", answer, got, err, out.String())
		}
	}
	if ok, err := askOn(strings.NewReader(""), &bytes.Buffer{})(context.Background(), scripts.Request{}); ok || err == nil {
		t.Error("no answer must not approve")
	}
	a := &App{Stdin: strings.NewReader("yes\n")}
	if a.terminalApprover() != nil {
		t.Error("a pipe isn't a person")
	}
}

// The deterministic-only benchmark scenario (benchmarks/README.md): the
// fixture's checks, with a provider that counts its calls.
func TestOpBenchmarkScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a module with an empty cache")
	}
	src := filepath.Join("..", "..", "benchmarks", "recoverability")
	p := &opProject{t: t, yes: true}
	home := t.TempDir()
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), Getenv: func(k string) string {
		if k == "HOME" { // the build cache goes there, never to the user's
			return home
		}
		return os.Getenv(k)
	}}
	p.app = &App{Env: env, Drivers: []provider.Driver{counting{calls: &p.calls}}}
	for from, to := range map[string]string{"fixture": env.Cwd, "moons": filepath.Join(env.Cwd, ".moons")} {
		if err := os.CopyFS(to, os.DirFS(filepath.Join(src, from))); err != nil {
			t.Fatal(err)
		}
	}
	check := func() ops.Result {
		d, err := p.app.dispatcher(slog.New(slog.DiscardHandler), p.approve)
		if err != nil {
			t.Fatal(err)
		}
		return d.Run(context.Background(), ops.Request{Operation: "script.run", Input: json.RawMessage(`{"moon":"quality","script":"check"}`), Allow: []ops.Capability{ops.Read}})
	}
	r := check()
	p.want(r, ops.Success, "")
	again := check()
	p.want(again, ops.Success, "")
	put(t, env.Cwd, map[string]string{"broken_test.go": "package installer\n\nimport \"testing\"\n\nfunc TestBroken(t *testing.T) { t.Fatal(\"broken\") }\n"})
	out := p.want(check(), ops.Failed, ops.CodeScriptFailed)
	if !strings.Contains(out.Stdout, "--- FAIL: TestBroken") {
		t.Errorf("the failure isn't in the output: %+v", out)
	}
	if n := p.calls.Load(); n != 0 || p.asked != 1 {
		t.Errorf("%d provider calls, asked %d times", n, p.asked)
	}
	t.Logf("provider calls 0, asked 1, %d ms with an empty build cache, %d ms with a warm one", r.DurationMS, again.DurationMS)
}
