package cli

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// TestHelperSSH plays ssh: it checks the command line, then runs
// `moons attach --stdio` against the test's server (MOONS_SSH=ok), or
// answers like an older server (MOONS_SSH=old).
func TestHelperSSH(t *testing.T) {
	mode := os.Getenv("MOONS_SSH")
	if mode == "" {
		return
	}
	args := os.Args[len(os.Args)-4:]
	if args[0] != "-T" || args[1] != "--" || args[2] != "me@vps" || !strings.HasPrefix(args[3], "moons attach --stdio") {
		fmt.Fprintln(os.Stderr, "bad ssh args:", args)
		os.Exit(255)
	}
	switch mode {
	case "old":
		bufio.NewReader(os.Stdin).ReadString('\n')
		fmt.Printf("{\"v\":%d,\"type\":\"welcome\",\"body\":{}}\n", session.Version+1) // a newer server
	case "refused": // an older server, which words its refusal from its own side
		bufio.NewReader(os.Stdin).ReadString('\n')
		fmt.Printf("{\"v\":%d,\"type\":\"refused\",\"err\":\"upgrade moons on this side\"}\n", session.Version-1)
	case "down":
		fmt.Fprintln(os.Stderr, "ssh: connect to host vps port 22: Connection refused")
		os.Exit(255)
	default:
		env := Env{Cwd: os.Getenv("MOONS_CWD"), Getenv: func(k string) string {
			if k == "XDG_RUNTIME_DIR" {
				return os.Getenv("MOONS_RUN")
			}
			return ""
		}}
		a := &App{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Env: env}
		os.Exit(a.Run([]string{"attach", "--stdio"}))
	}
	os.Exit(0)
}

func fakeSSH(env *Env, mode string) {
	run := env.Getenv("XDG_RUNTIME_DIR")
	cwd := env.Cwd
	env.Command = func(name string, args ...string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=TestHelperSSH", "--"}, args...)...)
		cmd.Env = append(os.Environ(), "MOONS_SSH="+mode, "MOONS_RUN="+run, "MOONS_CWD="+cwd)
		return cmd
	}
}

// attachApp runs `moons attach` with a RunProgram that records the first
// frame and detaches.
func attachApp(env Env, args ...string) (int, string, string, string) {
	var o, e syncBuf
	screen := ""
	a := &App{Stdout: &o, Stderr: &e, Env: env, RunProgram: func(m tea.Model) error {
		tm := m.(*tui.Model)
		tm.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
		screen = ansi.Strip(tm.Render())
		return nil
	}}
	code := a.Run(append([]string{"attach"}, args...))
	return code, o.String(), e.String(), screen
}

func TestAttachLocalAndOverSSH(t *testing.T) {
	env := serveEnv(t)
	if code, _, errOut, _ := attachApp(env); code != ExitError || !strings.Contains(errOut, "start one with `moons serve`") {
		t.Fatalf("no server: %d %q", code, errOut)
	}
	s := startServe(t, env)
	defer s.shutdown(t)

	code, out, errOut, screen := attachApp(env)
	if code != ExitOK || !strings.Contains(screen, "moon-a") || !strings.Contains(screen, "attached to") || !strings.Contains(out, "detached; the server keeps running") {
		t.Fatalf("local attach: %d %q %q\n%s", code, out, errOut, screen)
	}

	// Mission Control works on an attached session too (ADR 0009).
	if code, _, errOut, screen := attachApp(env, "--ui", "mission"); code != ExitOK || !strings.Contains(screen, "MOONS · Mission · attached to") {
		t.Fatalf("attach --ui mission: %d %q\n%s", code, errOut, screen)
	}

	fakeSSH(&env, "ok")
	code, out, errOut, screen = attachApp(env, "me@vps", "--root", env.Cwd)
	if code != ExitOK || !strings.Contains(screen, "attached to me@vps") || !strings.Contains(out, "detached") {
		t.Fatalf("ssh attach: %d %q %q\n%s", code, out, errOut, screen)
	}
}

// When ssh dies, attach says so and fails: it isn't a detach.
func TestAttachSaysTheConnectionWasLost(t *testing.T) {
	env := serveEnv(t)
	s := startServe(t, env)
	defer s.shutdown(t)
	fakeSSH(&env, "ok")
	start := env.Command
	var ssh *exec.Cmd
	env.Command = func(name string, args ...string) *exec.Cmd {
		ssh = start(name, args...)
		return ssh
	}
	var o, e syncBuf
	a := &App{Stdout: &o, Stderr: &e, Env: env, RunProgram: func(tea.Model) error {
		_ = ssh.Process.Kill()
		time.Sleep(time.Second) // Bubble Tea quits when the client notices
		return nil
	}}
	code := a.Run([]string{"attach", "me@vps", "--root", env.Cwd})
	if code != ExitError || !strings.Contains(e.String(), "the connection to the server was lost") || strings.Contains(o.String(), "detached") {
		t.Errorf("%d %q %q", code, o.String(), e.String())
	}
}

func TestAttachErrors(t *testing.T) {
	env := serveEnv(t)
	fakeSSH(&env, "old")
	if code, _, errOut, _ := attachApp(env, "me@vps"); code != ExitError || !strings.Contains(errOut, "upgrade moons on this side") {
		t.Errorf("version: %d %q", code, errOut)
	}
	fakeSSH(&env, "refused")
	if code, _, errOut, _ := attachApp(env, "me@vps"); code != ExitError || !strings.Contains(errOut, "upgrade moons on the other side") {
		t.Errorf("older server: %d %q", code, errOut)
	}
	fakeSSH(&env, "ok") // no server on the "remote"
	if code, _, errOut, _ := attachApp(env, "me@vps"); code != ExitError || !strings.Contains(errOut, "no server runs for") {
		t.Errorf("no remote server: %d %q", code, errOut)
	}
	fakeSSH(&env, "down")
	if code, _, errOut, _ := attachApp(env, "me@vps"); code != ExitError || !strings.Contains(errOut, "Connection refused") {
		t.Errorf("ssh failure: %d %q", code, errOut)
	}
	if code, _, _, _ := attachApp(env, "-oProxyCommand=x"); code != ExitInvalid {
		t.Errorf("option as host: %d", code)
	}
	if code, _, _, _ := attachApp(env, "me@vps", "--stdio"); code != ExitInvalid {
		t.Errorf("host with --stdio: %d", code)
	}
}
