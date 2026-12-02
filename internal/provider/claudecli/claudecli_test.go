package claudecli

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// fake builds a Driver whose `claude` prints the given outputs.
func fake(installed bool, version string, auth string, authErr error) (*Driver, *[]string) {
	var calls []string
	d := &Driver{
		LookPath: func(name string) (string, error) {
			if !installed {
				return "", exec.ErrNotFound
			}
			return "/fake/bin/" + name, nil
		},
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			switch strings.Join(args, " ") {
			case "--version":
				return []byte(version), nil
			case "auth status":
				return []byte(auth), authErr
			}
			return nil, errors.New("unexpected call")
		},
	}
	return d, &calls
}

func TestCheck(t *testing.T) {
	loggedIn := `{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","email":"someone@example.com"}`
	cases := []struct {
		name               string
		installed          bool
		version, auth      string
		authErr            error
		want               provider.State
		wantPlan, wantHint string
	}{
		{name: "missing binary", installed: false, want: provider.StateNotInstalled, wantHint: "install Claude Code"},
		{name: "old version", installed: true, version: "1.0.99 (Claude Code)", want: provider.StateOutdated, wantHint: "2.0.0 or newer"},
		{name: "unparsable version", installed: true, version: "weird", want: provider.StateOutdated},
		{name: "logged out JSON", installed: true, version: "2.1.334 (Claude Code)", auth: `{"loggedIn":false}`, authErr: errors.New("exit status 1"), want: provider.StateNotLoggedIn, wantHint: "log in"},
		{name: "logged out no JSON", installed: true, version: "2.1.334 (Claude Code)", auth: "", authErr: errors.New("exit status 1"), want: provider.StateNotLoggedIn},
		{name: "garbage output", installed: true, version: "2.1.334 (Claude Code)", auth: "hello", want: provider.StateError},
		{name: "connected", installed: true, version: "2.1.334 (Claude Code)", auth: loggedIn, want: provider.StateConnected, wantPlan: "pro"},
		{name: "console login", installed: true, version: "2.1.334 (Claude Code)", auth: `{"loggedIn":true,"authMethod":"console"}`, want: provider.StateConnected, wantPlan: "console"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, _ := fake(c.installed, c.version, c.auth, c.authErr)
			st, err := d.Check(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if st.State != c.want {
				t.Fatalf("state = %s, want %s (hint %q)", st.State, c.want, st.Hint)
			}
			if st.Mode != provider.ModeSubscription || st.Provider != "claude" || st.Driver != "claude-cli" {
				t.Errorf("unexpected identity %+v", st)
			}
			if c.wantPlan != "" && st.Plan != c.wantPlan {
				t.Errorf("plan = %q, want %q", st.Plan, c.wantPlan)
			}
			if c.wantHint != "" && !strings.Contains(st.Hint, c.wantHint) {
				t.Errorf("hint = %q, want it to contain %q", st.Hint, c.wantHint)
			}
		})
	}
}

// TestCheckOnlyAsksTheCLI makes sure Check never does more than run the CLI's
// own probes, and never surfaces account details.
func TestCheckOnlyAsksTheCLI(t *testing.T) {
	d, calls := fake(true, "2.1.334", `{"loggedIn":true,"subscriptionType":"max","email":"someone@example.com"}`, nil)
	st, _ := d.Check(context.Background())
	want := []string{"/fake/bin/claude --version", "/fake/bin/claude auth status"}
	if strings.Join(*calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls = %v, want %v", *calls, want)
	}
	if strings.Contains(st.Hint+st.Plan, "@") {
		t.Errorf("status leaks account details: %+v", st)
	}
}

func TestOlderThan(t *testing.T) {
	for _, c := range []struct {
		v    string
		want bool
	}{{"1.9.9", true}, {"2.0.0", false}, {"2.0.1", false}, {"10.0.0", false}} {
		if got := olderThan(c.v, "2.0.0"); got != c.want {
			t.Errorf("olderThan(%s) = %v", c.v, got)
		}
	}
}
