// Package provider defines the contract every model provider implements: a
// Driver checks that the provider can be used and streams a moon's turns.
// Drivers for subscriptions run the provider's official CLI as a subprocess and
// never read, copy or refresh its credentials.
package provider

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

// Mode is how a provider is reached.
type Mode string

const (
	ModeSubscription Mode = "subscription" // the official CLI owns the login
	ModeAPIKey       Mode = "api_key"      // a key from the OS keychain
	ModeLocal        Mode = "local"        // a local OpenAI-compatible server, no login (US-15)
)

// State is the outcome of Check.
type State string

const (
	StateConnected    State = "connected"
	StateNotInstalled State = "not_installed"
	StateNotLoggedIn  State = "not_logged_in"
	StateOutdated     State = "outdated"
	StateDisconnected State = "disconnected" // turned off by `moons logout`
	StateUnreachable  State = "unreachable"  // a local endpoint that didn't answer (US-15)
	StateError        State = "error"
)

// Status describes whether a provider can be used right now.
type Status struct {
	Provider string `json:"provider"` // "claude", "grok", "opencode", "openai", "gemini", "local"
	Driver   string `json:"driver"`   // "claude-cli", "anthropic-api", ...
	Mode     Mode   `json:"mode"`
	State    State  `json:"state"`
	Version  string `json:"version,omitempty"`
	Plan     string `json:"plan,omitempty"` // subscription tier as the CLI reports it
	Hint     string `json:"hint,omitempty"` // what the user should do next (already translated)
}

// Connected reports whether a moon can use the provider.
func (s Status) Connected() bool { return s.State == StateConnected }

// Driver is one way of reaching a provider.
type Driver interface {
	ID() string
	Provider() string
	Check(ctx context.Context) (Status, error)
	Stream(ctx context.Context, req Request) (<-chan Event, error)
}

// MCPPasser is implemented by drivers that hand Request.MCP to the model, so
// it can call the servers' tools. Drivers without it are chat-only: Moons
// gives their moons memory by recall instead (basalto US-8).
type MCPPasser interface{ PassesMCP() bool }

// PassesMCP reports whether d gives MCP servers to its model.
func PassesMCP(d Driver) bool {
	p, ok := d.(MCPPasser)
	return ok && p.PassesMCP()
}

// ToolLimiter is implemented by drivers that pass MCP servers and make sure
// the model runs only Request.AllowedTools, or asks first (US-25). They must
// also start the servers in Request.Dir (US-26).
type ToolLimiter interface{ LimitsTools() bool }

// LimitsTools reports whether a tool outside Request.AllowedTools can't run
// unasked through d. A chat-only driver calls no tools, so it does.
func LimitsTools(d Driver) bool {
	if l, ok := d.(ToolLimiter); ok {
		return l.LimitsTools()
	}
	return !PassesMCP(d)
}

// Access levels a moon may set (US-37).
const (
	AccessRead  = "read"  // read files in Dir
	AccessAsk   = "ask"   // also edit files and run commands, each one asked
	AccessWrite = "write" // edit files in Dir unasked; commands still asked
)

// Accesser is implemented by drivers that can give the model built-in file
// and shell tools (US-37).
type Accesser interface {
	// Capabilities lists the access levels the driver supports.
	Capabilities() []string
}

// Capabilities lists the access levels d supports; none for a driver
// without built-in tools.
func Capabilities(d Driver) []string {
	if a, ok := d.(Accesser); ok {
		return a.Capabilities()
	}
	return nil
}

// accessLevels is what each provider's subscription CLI can do. It must
// match the drivers' Capabilities (tested in package cli) and atlana-station's
// copy of the table.
var accessLevels = map[string][]string{
	"claude": {AccessRead, AccessAsk, AccessWrite},
	"openai": {AccessRead, AccessWrite}, // codex: a sandbox, no prompt
}

// AccessLevels lists what provider reached through mode can do. API keys and
// local models are chat only.
func AccessLevels(provider string, mode Mode) []string {
	if mode != ModeSubscription {
		return nil
	}
	return accessLevels[provider]
}

// ReportsTools reports whether provider reached through mode says which tools
// a turn used. For the others only the turn is known.
func ReportsTools(provider string, mode Mode) bool {
	return mode == ModeSubscription && (provider == "claude" || provider == "opencode")
}

// AccessProviders lists the providers whose subscription can do level.
func AccessProviders(level string) []string {
	var out []string
	for _, p := range []string{"claude", "openai"} {
		for _, l := range accessLevels[p] {
			if l == level {
				out = append(out, p)
			}
		}
	}
	return out
}

// toolModes are the ways of reaching a provider whose model can call MCP
// tools: an orchestrator needs one (US-42). It must match the drivers'
// PassesMCP (tested in package cli).
var toolModes = map[Mode][]string{
	ModeSubscription: {"claude", "openai"},
	ModeLocal:        {"local"},
}

// PassesTools reports whether provider reached through mode gives its model
// MCP tools.
func PassesTools(provider string, mode Mode) bool {
	return slices.Contains(toolModes[mode], provider)
}

// ToolProviders lists the subscriptions whose model can call MCP tools.
func ToolProviders() []string { return slices.Clone(toolModes[ModeSubscription]) }

// AccessDir is the absolute folder a request with access works in: Dir, or
// the app's own folder when Dir is "".
func AccessDir(dir string) (string, error) {
	if dir == "" {
		return os.Getwd()
	}
	return filepath.Abs(dir)
}

// Message is one turn of the conversation sent to the provider.
type Message struct {
	Role string `json:"role"` // "user" or "assistant"
	Text string `json:"text"`
}

// MCPServer is an MCP server a moon is allowed to use, already filtered by its allowlist.
type MCPServer struct {
	Name    string            `json:"name"`
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// Request is one model call.
type Request struct {
	Model        string
	System       string
	Messages     []Message
	MCP          []MCPServer
	AllowedTools []string
	MaxOutput    int
	Dir          string // where the MCP servers run (US-26); "" is the app's own folder
	// Access is what the model may change with the CLI's built-in tools
	// (US-37): "" (none), AccessRead, AccessAsk or AccessWrite, inside Dir.
	Access   string
	ResumeID string // provider session id, when the CLI supports resuming
	// Budget, when set, is checked before a backup model is tried (US-22):
	// an error stops the turn instead of spending more tokens.
	Budget func() error
}

// EventKind tells which field of Event is set.
type EventKind int

const (
	EventTextDelta EventKind = iota + 1
	EventToolCall
	EventToolResult
	EventPermissionRequest
	EventUsage
	EventDone
	EventError
	EventWarning // Text explains something that didn't stop the call (US-5: an MCP server failed)
)

// ToolInfo describes a tool call or its result.
type ToolInfo struct {
	ID, Name, Input, Output string
	IsError                 bool
}

// Permission is a request from the provider to run a tool; Reply answers it.
type Permission struct {
	Tool, Summary string
	Reply         func(allow bool)
	// Done, when set, is closed once the call that asked has ended: the
	// question can no longer be answered and should be dropped.
	Done <-chan struct{}
}

// Usage is the token count of one call. In is all the input, cached or
// not; Cached is the part of In the provider read from its cache.
type Usage struct {
	In, Out, Cached int
	CostUSD         float64
	Estimated       bool   // the server sent no counts; In/Out are guesses (US-15)
	Model           string // the model that ran it, when a moon has backups (US-22)
	Backup          bool   // Model is a backup model, not the moon's own (US-22)
	// Tried is the usage of the backup models that failed before Model
	// answered, already counted in the totals above (US-22).
	Tried []Usage
}

// Event is one item of a streamed reply.
type Event struct {
	Kind  EventKind
	Text  string
	Tool  *ToolInfo
	Perm  *Permission
	Usage *Usage
	Err   *Error
}

// Code is an error code from the tech spec's error taxonomy.
type Code string

const (
	CodeNotInstalled        Code = "provider_not_installed"
	CodeNotLoggedIn         Code = "provider_not_logged_in"
	CodeInvalidAPIKey       Code = "invalid_api_key"
	CodeRateLimited         Code = "rate_limited"
	CodeQuotaExceeded       Code = "quota_exceeded"
	CodeUnavailable         Code = "provider_unavailable"
	CodeStreamParse         Code = "stream_parse_error"
	CodeSpecInvalid         Code = "spec_invalid"
	CodeScriptFailed        Code = "script_failed"
	CodeScriptTimeout       Code = "script_timeout"
	CodeBudgetExceeded      Code = "budget_exceeded"
	CodeKeychainUnavailable Code = "keychain_unavailable"
	CodeStoreWriteFailed    Code = "store_write_failed"
	CodeUnsupportedMode     Code = "unsupported_mode"
	// CodeToolsUnsupported: the model rejects tool calls (basalto US-13);
	// the moon falls back to recall.
	CodeToolsUnsupported Code = "tools_unsupported"
	// CodeAccessUnsupported: the driver can't give the access the moon sets (US-37).
	CodeAccessUnsupported Code = "access_unsupported"
	// CodeCircuitOpen: calls ended rate limited too many times in a row,
	// and no call is made until a person resumes (deterministic-first US-4).
	CodeCircuitOpen Code = "circuit_open"
)

// Error is a provider error with a code from the taxonomy.
type Error struct {
	Code    Code
	Message string
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// IsCode reports whether err is a provider error with code c.
func IsCode(err error, c Code) bool {
	var pe *Error
	return errors.As(err, &pe) && pe.Code == c
}
