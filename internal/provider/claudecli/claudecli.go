// Package claudecli reaches Claude through the official `claude` CLI, so moons
// run on the user's own subscription. It only runs the CLI: it never reads,
// copies or refreshes Claude's credential files.
package claudecli

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// MinVersion is the oldest `claude` with `auth status` and stream-json output.
const MinVersion = "2.0.0"

// Runner runs a command and returns its standard output.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Driver is the claude-cli driver.
type Driver struct {
	LookPath func(string) (string, error)
	Run      Runner
	Timeout  time.Duration // per probe; default 10 s
	Command  Commander     // builds the streaming command; nil uses exec.Command
	TempDir  string        // where per-call MCP configs go; "" is the system temp dir
	// PermCommand runs moons' permission MCP server (`moons permission-mcp`);
	// --socket <path> is added. nil: no approvals, a tool outside the
	// allowlist is denied by claude and reported as a warning.
	PermCommand []string
}

// ID implements provider.Driver.
func (d *Driver) ID() string { return "claude-cli" }

// Provider implements provider.Driver.
func (d *Driver) Provider() string { return "claude" }

// PassesMCP: servers go in through --mcp-config.
func (d *Driver) PassesMCP() bool { return true }

// LimitsTools: --allowedTools, and the rest is asked or denied.
func (d *Driver) LimitsTools() bool { return true }

// Capabilities: read, ask (through the permission prompt tool) and write (US-37).
func (d *Driver) Capabilities() []string {
	return []string{provider.AccessRead, provider.AccessAsk, provider.AccessWrite}
}

var versionRE = regexp.MustCompile(`\d+\.\d+\.\d+`)

// authStatus is the part of `claude auth status` we read. Account details
// (email, org) are deliberately not decoded.
type authStatus struct {
	LoggedIn         bool   `json:"loggedIn"`
	AuthMethod       string `json:"authMethod"`
	SubscriptionType string `json:"subscriptionType"`
}

// Check implements provider.Driver: it finds `claude`, checks its version, and
// asks the CLI itself whether it is logged in.
func (d *Driver) Check(ctx context.Context) (provider.Status, error) {
	st := provider.Status{Provider: d.Provider(), Driver: d.ID(), Mode: provider.ModeSubscription}
	path, err := d.LookPath("claude")
	if err != nil {
		st.State = provider.StateNotInstalled
		st.Hint = i18n.T("install Claude Code (https://claude.com/claude-code), or use an API key")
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
		st.Hint = i18n.Sprintf("`claude --version` failed: %v", err)
		return st, nil
	}
	st.Version = versionRE.FindString(string(out))
	if st.Version == "" || olderThan(st.Version, MinVersion) {
		st.State = provider.StateOutdated
		st.Hint = i18n.Sprintf("claude %s or newer is needed; update it with `claude update`", MinVersion)
		return st, nil
	}

	out, err = d.Run(ctx, path, "auth", "status")
	var as authStatus
	if jerr := json.Unmarshal(out, &as); jerr != nil {
		// `auth status` exits non-zero when logged out but may still print JSON.
		if err != nil {
			st.State = provider.StateNotLoggedIn
			st.Hint = i18n.T("run `claude` and log in, then retry")
			return st, nil
		}
		st.State = provider.StateError
		st.Hint = i18n.T("unexpected output from `claude auth status`")
		return st, nil
	}
	if !as.LoggedIn {
		st.State = provider.StateNotLoggedIn
		st.Hint = i18n.T("run `claude` and log in, then retry")
		return st, nil
	}
	if as.AuthMethod != "" && as.AuthMethod != "claude.ai" {
		// Logged in with a Console key or a cloud provider: still the CLI's own login.
		st.Plan = as.AuthMethod
	} else {
		st.Plan = as.SubscriptionType
	}
	st.State = provider.StateConnected
	return st, nil
}

// olderThan compares two x.y.z versions.
func olderThan(v, minV string) bool {
	a, b := strings.Split(v, "."), strings.Split(minV, ".")
	for i := 0; i < 3; i++ {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x < y
		}
	}
	return false
}
