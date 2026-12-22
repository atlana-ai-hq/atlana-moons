// Package moonspec loads and validates moon definitions (moon.yaml) and the
// shared settings (moons.yaml) from one or more roots. A root is a folder
// such as ./.moons (project) or ~/.config/atlana-moons (global):
//
//	<root>/moons.yaml
//	<root>/moons/<name>/moon.yaml
//	<root>/moons/<name>/skills/<skill>/SKILL.md
//	<root>/moons/<name>/scripts/...
//
// Later roots override earlier ones by moon name, so pass the global root
// first and the project root last. Loading never writes to disk.
package moonspec

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"gopkg.in/yaml.v3"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec/schema"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// APIVersion is the only format version this build reads.
const APIVersion = "moons/v1"

// Moon is a moon.yaml.
type Moon struct {
	APIVersion string `yaml:"apiVersion" json:"apiVersion"`
	Name       string `yaml:"name" json:"name"`
	Provider   string `yaml:"provider" json:"provider"`
	Auth       string `yaml:"auth" json:"auth"`
	Model      string `yaml:"model" json:"model,omitempty"`
	// Endpoint is the OpenAI-compatible server of a `provider: local` moon (US-15).
	Endpoint string `yaml:"endpoint" json:"endpoint,omitempty"`
	Lead     bool   `yaml:"lead" json:"lead,omitempty"`
	// Role is the moon's job as written in the file; read it through
	// EffectiveRole, which applies the default. It doesn't depend on Lead.
	Role Role `yaml:"role" json:"role,omitempty"`
	// Custom is the definition of a custom role (US-34), filled by Load from
	// moons.yaml `roles:`; nil for a built-in role.
	Custom *CustomRole `yaml:"-" json:"custom_role,omitempty"`
	// Access is what the moon may change with its provider's built-in tools
	// (US-37); "" keeps them off.
	Access   string   `yaml:"access" json:"access,omitempty"`
	Context  Context  `yaml:"context" json:"context"`
	Goals    Goals    `yaml:"goals" json:"goals"`
	Skills   []string `yaml:"skills" json:"skills,omitempty"`
	Tools    Tools    `yaml:"tools" json:"tools,omitempty"`
	Scripts  []Script `yaml:"scripts" json:"scripts,omitempty"`
	Channels []string `yaml:"channels" json:"channels,omitempty"`
	Budget   Budget   `yaml:"budget" json:"budget,omitempty"`
	// Fallback lists backup models tried in order when the model fails
	// with an error another model can fix (US-22).
	Fallback []Fallback `yaml:"fallback" json:"fallback,omitempty"`
	// Memory turns on Basalto session memory (atlana-basalto); nil means off.
	Memory *Memory `yaml:"memory" json:"memory,omitempty"`
}

// Role is what a moon is for (US-24).
type Role string

const (
	RoleWorker       Role = "worker"
	RoleOrchestrator Role = "orchestrator"
	RoleWatcher      Role = "watcher"
)

// WatchRule is what happens on a watcher rule's alert beyond the alert
// itself (US-36).
type WatchRule struct {
	// Fix starts a fix task when the rule alerts on a task; nil for none.
	Fix *Fix `yaml:"fix" json:"fix,omitempty"`
}

// Fix names the worker that fixes what a rule found, and how many fixes one
// task may get.
type Fix struct {
	Moon string `yaml:"moon" json:"moon"`
	// Max is the most fix tasks one alerted task starts; 0 means 1.
	Max int `yaml:"max" json:"max,omitempty"`
}

// Limit is the most fix tasks one alerted task starts.
func (f Fix) Limit() int { return max(f.Max, 1) }

// Watcher rules a fix may follow (US-36). secret_leak never starts one: it
// pauses the moon instead.
var FixRules = []string{"dangerous_cmd", "test_fail", "token_burn"}

// CodeInvalidFix marks a `watch:` fix that can't run (US-36).
const CodeInvalidFix = "invalid_fix"

// CustomRole is a role type defined in moons.yaml `roles:` (US-34): a
// built-in base (worker or watcher) narrowed to the listed tools and scripts.
// It can never do more than its base.
type CustomRole struct {
	Base Role `yaml:"base" json:"base"`
	// Tools are the MCP tools the role may use, as "<server>/<tool>"; none
	// listed means none.
	Tools []string `yaml:"tools" json:"tools,omitempty"`
	// Scripts are the declared scripts it may run, by name; none means none.
	Scripts []string `yaml:"scripts" json:"scripts,omitempty"`
	// ReadOnly keeps the role to what is marked read_only, even a worker in
	// its worktree. A watcher base always is.
	ReadOnly bool `yaml:"read_only" json:"read_only,omitempty"`
	// Purpose is added to the system prompt of every moon with the role.
	Purpose string `yaml:"purpose" json:"purpose,omitempty"`
}

// AllowsTool reports whether the role lists tool of server.
func (c *CustomRole) AllowsTool(server, tool string) bool {
	return slices.Contains(c.Tools, server+"/"+tool)
}

// AllowsScript reports whether the role lists the script.
func (c *CustomRole) AllowsScript(name string) bool { return slices.Contains(c.Scripts, name) }

// Limited reports whether the role keeps the moon to what is marked
// read_only wherever it works.
func (c *CustomRole) Limited() bool { return c.ReadOnly || c.Base != RoleWorker }

// Builtin reports whether r is one of the three built-in roles.
func (r Role) Builtin() bool {
	return r == RoleWorker || r == RoleOrchestrator || r == RoleWatcher
}

// CodeInvalidRole marks the issue for a role outside the enum.
const CodeInvalidRole = "invalid_role"

// Access codes (US-37): a value outside the enum or a role that can't have
// it, and a provider that can't do it.
const (
	CodeInvalidAccess     = "invalid_access"
	CodeAccessUnsupported = "access_unsupported"
)

// EffectiveRole is the moon's built-in role, worker when the file sets none;
// a custom role gives its base. An invalid or unresolved role comes back as
// written, never as worker, so it is limited like any role but a worker.
func (m Moon) EffectiveRole() Role {
	if m.Role == "" {
		return RoleWorker
	}
	if m.Custom != nil && !m.Role.Builtin() {
		return m.Custom.Base
	}
	return m.Role
}

// RoleName is the role as the user named it, for display: a custom role's
// own name, worker when the file sets none.
func (m Moon) RoleName() Role {
	if m.Role == "" {
		return RoleWorker
	}
	return m.Role
}

// RoleEnforced reports whether the role limits what the moon may do: only
// when the file sets one, so moons written before roles keep working (US-25).
func (m Moon) RoleEnforced() bool { return m.Role != "" }

// Memory is a moon's Basalto memory: where it writes and what it may read.
type Memory struct {
	Mode          string   `yaml:"mode" json:"mode"`
	Namespace     string   `yaml:"namespace" json:"namespace,omitempty"`
	ReadFrom      []string `yaml:"read_from" json:"read_from,omitempty"`
	RetentionDays int      `yaml:"retention_days" json:"retention_days,omitempty"`
}

// MemoryServerName is the MCP server name of a moon's Basalto memory.
const MemoryServerName = "basalto"

// SharedNamespace is Basalto's namespace common to IDEs and shared moons.
const SharedNamespace = "shared"

// MemoryServer translates the memory block into the scoped Basalto MCP
// server: `basalto mcp --write <ns> --read <ns>[,read_from...]`. The scope
// is fixed per process, so the moon can't widen it. ok is false when memory
// is off or omitted: then no server starts.
func (m Moon) MemoryServer() (srv MCPServer, ok bool) {
	if m.Memory == nil {
		return MCPServer{}, false
	}
	var ns string
	switch m.Memory.Mode {
	case "shared":
		ns = SharedNamespace
	case "isolated":
		ns = "moon:" + m.Name
		if m.Memory.Namespace != "" {
			ns = m.Memory.Namespace
		}
	default:
		return MCPServer{}, false
	}
	read := []string{ns}
	for _, r := range m.Memory.ReadFrom {
		if r != ns && !slices.Contains(read, r) {
			read = append(read, r)
		}
	}
	return MCPServer{Server: MemoryServerName, Command: "basalto",
		Args: []string{"mcp", "--write", ns, "--read", strings.Join(read, ",")}}, true
}

// Fallback is one backup model. An empty Provider means the moon's own.
type Fallback struct {
	Provider string `yaml:"provider,omitempty" json:"provider,omitempty"`
	Auth     string `yaml:"auth,omitempty" json:"auth,omitempty"`
	Model    string `yaml:"model,omitempty" json:"model,omitempty"`
	Endpoint string `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
}

// MaxFallbacks is how many backup models a moon may list.
const MaxFallbacks = 5

// Context is a moon's context window settings.
type Context struct {
	MaxTokens       int     `yaml:"max_tokens" json:"max_tokens"`
	CompactAt       float64 `yaml:"compact_at" json:"compact_at"`
	KeepRecentTurns int     `yaml:"keep_recent_turns" json:"keep_recent_turns"`
}

// Goals tell a moon why it exists and what it does.
type Goals struct {
	Purpose string   `yaml:"purpose" json:"purpose"`
	Tasks   []string `yaml:"tasks" json:"tasks"`
}

// Tools lists the MCP servers a moon may use.
type Tools struct {
	MCP []MCPServer `yaml:"mcp" json:"mcp,omitempty"`
}

// MCPServer is one allowed MCP server; an empty Allow means all its tools.
type MCPServer struct {
	Server  string `yaml:"server" json:"server"`
	Command string `yaml:"command" json:"command"`
	// Pack names a pack vendored in <moon>/packs/<pack> (US-11); its
	// mcp.json gives Command, Args and Env.
	Pack  string            `yaml:"pack" json:"pack,omitempty"`
	Args  []string          `yaml:"args" json:"args,omitempty"`
	Env   map[string]string `yaml:"env" json:"env,omitempty"`
	Allow []string          `yaml:"allow" json:"allow,omitempty"`
	// ReadOnly names the tools that change nothing (US-25). It is the
	// author's word, not checked; a tool left out counts as writing.
	ReadOnly []string `yaml:"read_only" json:"read_only,omitempty"`
}

// Script is a declared token-saving script.
type Script struct {
	Name           string `yaml:"name" json:"name"`
	Run            string `yaml:"run" json:"run"`
	When           string `yaml:"when" json:"when,omitempty"`
	TimeoutS       int    `yaml:"timeout_s" json:"timeout_s"`
	MaxOutputBytes int    `yaml:"max_output_bytes" json:"max_output_bytes"`
	// ReadOnly says the script changes nothing (US-25), as MCPServer.ReadOnly.
	ReadOnly bool `yaml:"read_only" json:"read_only,omitempty"`
}

// Budget limits a moon's token use; 0 means unlimited.
type Budget struct {
	MaxTokensPerSession int `yaml:"max_tokens_per_session" json:"max_tokens_per_session,omitempty"`
}

// Settings is a moons.yaml.
type Settings struct {
	APIVersion string    `yaml:"apiVersion" json:"apiVersion,omitempty"`
	Channels   []Channel `yaml:"channels" json:"channels,omitempty"`
	Defaults   Defaults  `yaml:"defaults" json:"defaults,omitempty"`
	Groups     Groups    `yaml:"groups" json:"groups,omitempty"`
	Tasks      Tasks     `yaml:"tasks" json:"tasks,omitempty"`
	// Orchestrator picks the orchestrator a /goal without --to goes to
	// (US-52); a project root's value replaces a global one.
	Orchestrator OrchestratorSettings `yaml:"orchestrator" json:"orchestrator,omitempty"`
	// Roles are custom role types by name (US-34); a project root overrides
	// a global one of the same name.
	Roles map[string]CustomRole `yaml:"roles" json:"roles,omitempty"`
	// Watch configures the watcher's rules by name (US-36); a project root
	// overrides a global rule of the same name.
	Watch map[string]WatchRule `yaml:"watch" json:"watch,omitempty"`
	// Workers are the machines a task may run on over ssh (US-33); a project
	// root overrides a global worker of the same host.
	Workers []Worker `yaml:"workers" json:"workers,omitempty"`
	// Remote sends approved work out as a PR (US-35); only the project's
	// moons.yaml may set it.
	Remote *Remote `yaml:"remote" json:"remote,omitempty"`
	// Budget caps the project's model calls together (deterministic-first
	// US-4); a project's value overrides a global one, field by field.
	Budget ProjectBudget `yaml:"budget" json:"budget,omitempty"`
	// Ops is moons.yaml `ops:` (deterministic-first US-5).
	Ops OpsSettings `yaml:"ops" json:"ops,omitempty"`
	// Constellations are the catalogues of shared moons and packs (US-17,
	// US-18): github: sources, searched in order; none means the public one.
	Constellations Catalogues `yaml:"constellations" json:"constellations,omitempty"`
}

// Remote is `remote:` in the project's moons.yaml (US-35): push approved
// work as moons/pr-<id>, open a PR with gh, and merge it on the host once
// its checks pass when Merge is on_green.
type Remote struct {
	PR    bool   `yaml:"pr" json:"pr,omitempty"`
	Merge string `yaml:"merge" json:"merge,omitempty"` // "off" or "on_green"
	Repo  string `yaml:"repo" json:"repo,omitempty"`   // default origin
	Base  string `yaml:"base" json:"base,omitempty"`   // default the upstream of the checked-out branch
	Wait  string `yaml:"wait" json:"wait,omitempty"`   // how long merge waits for checks; default 2h
}

// Remote merge modes.
const (
	MergeOff     = "off"
	MergeOnGreen = "on_green"
)

// CodeInvalidRemote is the issue code of a refused remote: section.
const CodeInvalidRemote = "invalid_remote"

// RemoteRepo is the git remote to push to.
func (r Remote) RemoteRepo() string {
	if r.Repo == "" {
		return "origin"
	}
	return r.Repo
}

// MergeOn reports whether PRs merge on the host once green.
func (r Remote) MergeOn() bool { return r.PR && r.Merge == MergeOnGreen }

// WaitFor is how long merge waits for checks.
func (r Remote) WaitFor() time.Duration {
	if d, err := time.ParseDuration(r.Wait); err == nil && r.Wait != "" {
		return d
	}
	return 2 * time.Hour
}

// check refuses what remote: can't be.
func (r Remote) check() (field, msg string) {
	switch {
	case r.Merge != "" && r.Merge != MergeOff && r.Merge != MergeOnGreen:
		return "remote.merge", i18n.Sprintf("remote.merge must be off or on_green, not %q", r.Merge)
	case r.Merge == MergeOnGreen && !r.PR:
		return "remote.merge", i18n.T("remote.merge: on_green needs remote.pr: true")
	case r.Repo != "" && !ValidWorkerName(r.Repo):
		return "remote.repo", i18n.Sprintf("remote.repo %q must be a git remote name", r.Repo)
	case r.Base != "" && !ValidWorkerName(r.Base):
		return "remote.base", i18n.Sprintf("remote.base %q must be a branch name", r.Base)
	}
	if r.Wait != "" {
		d, err := time.ParseDuration(r.Wait)
		if err != nil || d < 10*time.Minute || d > 24*time.Hour {
			return "remote.wait", i18n.Sprintf("remote.wait %q must be a duration from 10m to 24h", r.Wait)
		}
	}
	return "", ""
}

// Worker is a machine a delegated task may run on (US-33): an ssh
// destination, and the git remote both machines push to and fetch from.
type Worker struct {
	Host string `yaml:"host" json:"host"`
	Repo string `yaml:"repo" json:"repo"`
}

// workerRE keeps host and repo from reading as ssh or git options, or
// reaching a shell.
var workerRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._@:/-]{0,200}$`)

// ValidWorkerName reports whether v may be a worker's host or repo.
func ValidWorkerName(v string) bool { return workerRE.MatchString(v) }

// Worker returns the worker on host.
func (s Settings) Worker(host string) (Worker, bool) {
	for _, w := range s.Workers {
		if w.Host == host {
			return w, true
		}
	}
	return Worker{}, false
}

// Catalogues is a list of catalogue sources; YAML may give one string.
type Catalogues []string

// UnmarshalYAML accepts a string or a list of strings.
func (c *Catalogues) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*c = Catalogues{n.Value}
		return nil
	}
	var list []string
	if err := n.Decode(&list); err != nil {
		return err
	}
	*c = list
	return nil
}

// Groups are settings for group proposals (US-14).
type Groups struct {
	// MaxProposalsPerHour caps each moon's group proposals; 0 means 2.
	MaxProposalsPerHour int `yaml:"max_proposals_per_hour" json:"max_proposals_per_hour,omitempty"`
}

// Tasks are limits on delegated work (US-49).
type Tasks struct {
	// MaxRunning caps the tasks working at once; 0 means no cap.
	MaxRunning int `yaml:"max_running" json:"max_running,omitempty"`
	// GoalBudget is a goal's token budget when /goal gives none; 0 means
	// none.
	GoalBudget int `yaml:"goal_budget" json:"goal_budget,omitempty"`
	// TaskBudget is the most tokens one task's moon may use, over all its
	// turns (deterministic-first US-4); 0 means none.
	TaskBudget int `yaml:"task_budget" json:"task_budget,omitempty"`
	// Context is what a task's follow-up turns send (deterministic-first
	// US-6): "history" (the default, "") sends every earlier turn;
	// "manifest" sends the earlier messages, the last reply and the task's
	// context.manifest in place of the other replies.
	Context string `yaml:"context" json:"context,omitempty"`
}

// Task context modes (Tasks.Context).
const (
	TaskContextHistory  = "history"
	TaskContextManifest = "manifest"
)

// OpsSettings is moons.yaml `ops:`. MCP offers moons' read-only operations
// to the moons' models as MCP tools; off unless set. A project's value
// overrides a global one.
type OpsSettings struct {
	MCP *bool `yaml:"mcp" json:"mcp,omitempty"`
}

// MCPOn says whether the ops tools are on.
func (o OpsSettings) MCPOn() bool { return o.MCP != nil && *o.MCP }

// ProjectBudget is moons.yaml `budget:` (deterministic-first US-4). Each
// is checked before every model call the app makes; 0 means none.
type ProjectBudget struct {
	// MaxTokens is the most tokens the project's calls may use together,
	// counted until a person raises or resets it.
	MaxTokens int `yaml:"max_tokens" json:"max_tokens,omitempty"`
	// MaxCalls is the most model calls, counted the same way.
	MaxCalls int `yaml:"max_calls" json:"max_calls,omitempty"`
	// RateLimitTrips is how many calls in a row may end rate limited before
	// no call is made until a person resumes; 0 is the default, 2.
	RateLimitTrips int `yaml:"rate_limit_trips" json:"rate_limit_trips,omitempty"`
}

// OrchestratorSettings is moons.yaml `orchestrator:` (US-52).
type OrchestratorSettings struct {
	// Default is the orchestrator a /goal without --to goes to.
	Default string `yaml:"default" json:"default,omitempty"`
}

// Channel is a long-lived room declared in moons.yaml.
type Channel struct {
	Name    string `yaml:"name" json:"name"`
	Purpose string `yaml:"purpose" json:"purpose,omitempty"`
}

// Defaults are settings shared by every moon.
type Defaults struct {
	SummaryModel string        `yaml:"summary_model" json:"summary_model,omitempty"`
	Group        GroupDefaults `yaml:"group" json:"group,omitempty"`
}

// GroupDefaults are the default group limits.
type GroupDefaults struct {
	MaxTurns  int `yaml:"max_turns" json:"max_turns,omitempty"`
	MaxTokens int `yaml:"max_tokens" json:"max_tokens,omitempty"`
}

// Source says which root a moon came from.
type Source string

const (
	SourceGlobal  Source = "global"
	SourceProject Source = "project"
	SourcePath    Source = "path" // a root given on the command line
)

// Root is a folder to load moons from.
type Root struct {
	Dir    string
	Source Source
}

// Loaded is a moon with where it came from.
type Loaded struct {
	Moon       Moon   `json:"moon"`
	Dir        string `json:"dir"`
	Source     Source `json:"source"`
	Overrides  string `json:"overrides,omitempty"` // dir of the moon it replaced
	Valid      bool   `json:"valid"`
	definition string
}

// Issue is one validation error, printed as `file:field: message`.
type Issue struct {
	File    string `json:"file"`
	Field   string `json:"field,omitempty"`
	Code    string `json:"code,omitempty"` // stable id, for issues that have one
	Message string `json:"message"`
}

func (i Issue) String() string {
	if i.Field == "" {
		return i.File + ": " + i.Message
	}
	return i.File + ":" + i.Field + ": " + i.Message
}

// Result is what Load found.
type Result struct {
	Moons    []Loaded `json:"moons"`
	Settings Settings `json:"settings"`
	Issues   []Issue  `json:"issues,omitempty"`
	// roleFiles is the moons.yaml each custom role came from.
	roleFiles map[string]string
	// watchFiles is the moons.yaml each watch rule came from.
	watchFiles map[string]string
}

// OK reports whether there are no issues.
func (r *Result) OK() bool { return len(r.Issues) == 0 }

// Find returns the moon with that name.
func (r *Result) Find(name string) (Loaded, bool) {
	for _, m := range r.Moons {
		if m.Moon.Name == name {
			return m, true
		}
	}
	return Loaded{}, false
}

var (
	compileOnce          sync.Once
	moonSch, settingsSch *jsonschema.Schema
	compileErr           error
	printer              = message.NewPrinter(language.English)
)

func schemas() (*jsonschema.Schema, *jsonschema.Schema, error) {
	compileOnce.Do(func() {
		c := jsonschema.NewCompiler()
		for url, b := range map[string][]byte{"moon.schema.json": schema.Moon, "moons.schema.json": schema.Moons} {
			doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
			if err != nil {
				compileErr = err
				return
			}
			if err := c.AddResource(url, doc); err != nil {
				compileErr = err
				return
			}
		}
		if moonSch, compileErr = c.Compile("moon.schema.json"); compileErr != nil {
			return
		}
		settingsSch, compileErr = c.Compile("moons.schema.json")
	})
	return moonSch, settingsSch, compileErr
}

// Load reads every root in order. Missing roots are skipped. The error is only
// for problems that stop loading (the embedded schema fails to compile);
// invalid moons are reported in Result.Issues.
func Load(roots []Root) (*Result, error) {
	if _, _, err := schemas(); err != nil {
		return nil, fmt.Errorf("embedded schema: %w", err)
	}
	res := &Result{}
	byName := map[string]int{}
	for _, root := range roots {
		dir, err := filepath.Abs(root.Dir)
		if err != nil {
			return nil, err
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			continue
		}
		loadSettings(dir, root.Source, res)
		seen := map[string]string{}
		entries, err := os.ReadDir(filepath.Join(dir, "moons"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			res.add(filepath.Join(dir, "moons"), "", i18n.Sprintf("can't read: %v", err))
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			mdir := filepath.Join(dir, "moons", e.Name())
			file := filepath.Join(mdir, "moon.yaml")
			if _, err := os.Stat(file); err != nil {
				continue
			}
			l, ok := loadMoon(file, mdir, root.Source, res)
			if !ok && l.Moon.Name == "" {
				continue
			}
			if prev, dup := seen[l.Moon.Name]; dup {
				res.add(file, "name", i18n.Sprintf("duplicate moon name %q (also in %s)", l.Moon.Name, prev))
				continue
			}
			seen[l.Moon.Name] = file
			if i, exists := byName[l.Moon.Name]; exists {
				l.Overrides = res.Moons[i].Dir
				res.Moons[i] = l
				continue
			}
			byName[l.Moon.Name] = len(res.Moons)
			res.Moons = append(res.Moons, l)
		}
	}
	checkChannels(res)
	checkCustomRoles(res)
	checkFixes(res)
	sort.Slice(res.Moons, func(i, j int) bool { return res.Moons[i].Moon.Name < res.Moons[j].Moon.Name })
	checkOrchestrators(res)
	return res, nil
}

// Orchestrator issue codes (US-42, US-52).
const (
	CodeOrchestratorToolsNeeded = "orchestrator_tools_needed"
	CodeUnknownOrchestrator     = "unknown_orchestrator"
)

// checkOrchestrators keeps orchestrators on a provider whose model can
// call tools (US-42): an orchestrator works through its MCP tools. The
// others are made invalid, so the app skips them. A project may have more
// than one (US-52); orchestrator.default must name a valid one.
func checkOrchestrators(res *Result) {
	for i := range res.Moons {
		l := &res.Moons[i]
		if !l.Valid || !l.Moon.RoleEnforced() || l.Moon.EffectiveRole() != RoleOrchestrator {
			continue
		}
		if !provider.PassesTools(l.Moon.Provider, provider.Mode(l.Moon.Auth)) {
			l.Valid = false
			res.Issues = append(res.Issues, Issue{File: filepath.Join(l.Dir, "moon.yaml"), Field: "provider", Code: CodeOrchestratorToolsNeeded,
				Message: OrchestratorToolsNeeded(l.Moon)})
		}
	}
	def := res.Settings.Orchestrator.Default
	if def == "" {
		return
	}
	if l, ok := res.Find(def); !ok || !l.Valid || !l.Moon.RoleEnforced() || l.Moon.EffectiveRole() != RoleOrchestrator {
		res.Issues = append(res.Issues, Issue{File: "moons.yaml", Field: "orchestrator.default", Code: CodeUnknownOrchestrator,
			Message: i18n.Sprintf("orchestrator.default is %s, which isn't a valid orchestrator", def)})
		res.Settings.Orchestrator.Default = ""
	}
}

// Orchestrators are the valid orchestrators' names, sorted (US-52).
func (r *Result) Orchestrators() []string {
	var out []string
	for _, l := range r.Moons {
		if l.Valid && l.Moon.RoleEnforced() && l.Moon.EffectiveRole() == RoleOrchestrator {
			out = append(out, l.Moon.Name)
		}
	}
	return out
}

// OrchestratorToolsNeeded says why m can't be the orchestrator: its
// provider gives the model no tools.
func OrchestratorToolsNeeded(m Moon) string {
	return i18n.Sprintf("%s runs on %s (auth %s), which can't call tools; an orchestrator needs a subscription of %s, or a local model", m.Name, m.Provider, m.Auth, strings.Join(provider.ToolProviders(), ", "))
}

func (r *Result) add(file, field, msg string) {
	r.Issues = append(r.Issues, Issue{File: file, Field: field, Message: msg})
}

// decode parses YAML, validates it against sch and decodes it into out.
func decode(file string, sch *jsonschema.Schema, out any, res *Result) bool {
	raw, err := os.ReadFile(file)
	if err != nil {
		res.add(file, "", i18n.Sprintf("can't read: %v", err))
		return false
	}
	var doc any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		res.add(file, "", i18n.Sprintf("invalid YAML: %v", err))
		return false
	}
	if doc == nil {
		doc = map[string]any{}
	}
	b, err := json.Marshal(doc)
	if err != nil {
		res.add(file, "", i18n.Sprintf("can't be represented as JSON: %v", err))
		return false
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		res.add(file, "", i18n.Sprintf("can't be represented as JSON: %v", err))
		return false
	}
	ok := true
	if err := sch.Validate(inst); err != nil {
		ok = false
		var ve *jsonschema.ValidationError
		if errors.As(err, &ve) {
			for _, leaf := range leaves(ve) {
				if sch == moonSch && slices.Equal(leaf.InstanceLocation, []string{"role"}) {
					res.Issues = append(res.Issues, Issue{File: file, Field: "role", Code: CodeInvalidRole,
						Message: i18n.T("invalid role: use worker, orchestrator, watcher or a role from roles: in moons.yaml, or leave it out for worker")})
					continue
				}
				if sch == moonSch && slices.Equal(leaf.InstanceLocation, []string{"access"}) {
					res.Issues = append(res.Issues, Issue{File: file, Field: "access", Code: CodeInvalidAccess,
						Message: i18n.T("invalid access: use read, ask or write, or leave it out")})
					continue
				}
				res.add(file, strings.Join(leaf.InstanceLocation, "."), leaf.ErrorKind.LocalizedString(printer))
			}
		} else {
			res.add(file, "", err.Error())
		}
	}
	// Decode even when invalid, so callers still learn the moon's name.
	_ = yaml.Unmarshal(raw, out)
	return ok
}

func leaves(ve *jsonschema.ValidationError) []*jsonschema.ValidationError {
	if len(ve.Causes) == 0 {
		return []*jsonschema.ValidationError{ve}
	}
	var out []*jsonschema.ValidationError
	for _, c := range ve.Causes {
		out = append(out, leaves(c)...)
	}
	return out
}

func loadSettings(dir string, source Source, res *Result) {
	file := filepath.Join(dir, "moons.yaml")
	if _, err := os.Stat(file); err != nil {
		return
	}
	_, sch, _ := schemas()
	var s Settings
	if !decode(file, sch, &s, res) {
		return
	}
	// Channels add up across roots; later defaults win.
	have := map[string]bool{}
	for _, c := range res.Settings.Channels {
		have[c.Name] = true
	}
	for _, c := range s.Channels {
		if !have[c.Name] {
			res.Settings.Channels = append(res.Settings.Channels, c)
		}
	}
	if s.Defaults.SummaryModel != "" {
		res.Settings.Defaults.SummaryModel = s.Defaults.SummaryModel
	}
	if s.Defaults.Group.MaxTurns != 0 {
		res.Settings.Defaults.Group.MaxTurns = s.Defaults.Group.MaxTurns
	}
	if s.Defaults.Group.MaxTokens != 0 {
		res.Settings.Defaults.Group.MaxTokens = s.Defaults.Group.MaxTokens
	}
	if len(s.Constellations) > 0 {
		res.Settings.Constellations = s.Constellations
	}
	if s.Groups.MaxProposalsPerHour != 0 {
		res.Settings.Groups.MaxProposalsPerHour = s.Groups.MaxProposalsPerHour
	}
	if s.Tasks.MaxRunning != 0 {
		res.Settings.Tasks.MaxRunning = s.Tasks.MaxRunning
	}
	if s.Orchestrator.Default != "" {
		res.Settings.Orchestrator.Default = s.Orchestrator.Default
	}
	if s.Tasks.GoalBudget != 0 {
		res.Settings.Tasks.GoalBudget = s.Tasks.GoalBudget
	}
	if s.Tasks.TaskBudget != 0 {
		res.Settings.Tasks.TaskBudget = s.Tasks.TaskBudget
	}
	if s.Tasks.Context != "" {
		res.Settings.Tasks.Context = s.Tasks.Context
	}
	if s.Ops.MCP != nil {
		res.Settings.Ops.MCP = s.Ops.MCP
	}
	if s.Budget.MaxTokens != 0 {
		res.Settings.Budget.MaxTokens = s.Budget.MaxTokens
	}
	if s.Budget.MaxCalls != 0 {
		res.Settings.Budget.MaxCalls = s.Budget.MaxCalls
	}
	if s.Budget.RateLimitTrips != 0 {
		res.Settings.Budget.RateLimitTrips = s.Budget.RateLimitTrips
	}
	for name, r := range s.Roles {
		if Role(name).Builtin() || !roleNameRE(name) || len(name) > 41 {
			res.add(file, "roles."+name, i18n.Sprintf("role name %q must be lowercase letters, digits and dashes, and not worker, orchestrator or watcher", name))
			continue
		}
		if res.Settings.Roles == nil {
			res.Settings.Roles = map[string]CustomRole{}
		}
		res.Settings.Roles[name] = r
		res.roleFiles = setKey(res.roleFiles, name, file)
	}
	if s.Remote != nil {
		switch field, msg := s.Remote.check(); {
		case source != SourceProject:
			res.Issues = append(res.Issues, Issue{File: file, Field: "remote", Code: CodeInvalidRemote, Message: i18n.T("remote: may only be set in the project's moons.yaml, not the global one")})
		case msg != "":
			res.Issues = append(res.Issues, Issue{File: file, Field: field, Code: CodeInvalidRemote, Message: msg})
		default:
			rm := *s.Remote
			res.Settings.Remote = &rm
		}
	}
	for i, w := range s.Workers {
		field := fmt.Sprintf("workers.%d", i)
		switch {
		case !ValidWorkerName(w.Host):
			res.add(file, field+".host", i18n.Sprintf("worker host %q must be an ssh destination: letters, digits and . _ @ : / -, not starting with -", w.Host))
			continue
		case !ValidWorkerName(w.Repo):
			res.add(file, field+".repo", i18n.Sprintf("worker repo %q must be a git remote name: letters, digits and . _ / -, not starting with -", w.Repo))
			continue
		}
		if j := slices.IndexFunc(s.Workers[:i], func(o Worker) bool { return o.Host == w.Host }); j >= 0 {
			res.add(file, field+".host", i18n.Sprintf("worker %s is listed twice", w.Host))
			continue
		}
		res.Settings.Workers = slices.DeleteFunc(res.Settings.Workers, func(o Worker) bool { return o.Host == w.Host })
		res.Settings.Workers = append(res.Settings.Workers, w)
	}
	for rule, w := range s.Watch {
		if rule != "secret_leak" && !slices.Contains(FixRules, rule) {
			res.add(file, "watch."+rule, i18n.Sprintf("unknown watcher rule %q: use secret_leak, %s", rule, strings.Join(FixRules, ", ")))
			continue
		}
		if res.Settings.Watch == nil {
			res.Settings.Watch = map[string]WatchRule{}
		}
		res.Settings.Watch[rule] = w
		res.watchFiles = setKey(res.watchFiles, rule, file)
	}
}

func setKey(m map[string]string, k, v string) map[string]string {
	if m == nil {
		m = map[string]string{}
	}
	m[k] = v
	return m
}

func loadMoon(file, mdir string, src Source, res *Result) (Loaded, bool) {
	sch, _, _ := schemas()
	before := len(res.Issues)
	l := Loaded{Dir: mdir, Source: src, definition: file}
	decode(file, sch, &l.Moon, res)
	m := &l.Moon
	checkProvider(file, m, res)
	checkFallback(file, m, res)
	if m.Auth == "" {
		m.Auth = "subscription"
	}
	checkAccess(file, m, res)
	if m.Context.CompactAt == 0 {
		m.Context.CompactAt = 0.8
	}
	if m.Context.KeepRecentTurns == 0 {
		m.Context.KeepRecentTurns = 6
	}
	for i := range m.Scripts {
		if m.Scripts[i].TimeoutS == 0 {
			m.Scripts[i].TimeoutS = 60
		}
		if m.Scripts[i].MaxOutputBytes == 0 {
			m.Scripts[i].MaxOutputBytes = 16384
		}
	}
	for i, s := range m.Skills {
		field := fmt.Sprintf("skills.%d", i)
		p, err := inside(mdir, s)
		if err != nil {
			res.add(file, field, err.Error())
			continue
		}
		if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
			res.add(file, field, i18n.Sprintf("skill %q not found", s))
			continue
		}
		for _, msg := range validateSkill(p) {
			res.add(file, field, msg)
		}
	}
	if _, on := m.MemoryServer(); on {
		for i, srv := range m.Tools.MCP {
			if srv.Server == MemoryServerName {
				res.add(file, fmt.Sprintf("tools.mcp.%d.server", i), i18n.Sprintf("server name %q is taken by the memory block", srv.Server))
			}
		}
	}
	for i := range m.Tools.MCP {
		srv := &m.Tools.MCP[i]
		if msg := resolvePackServer(mdir, srv); msg != "" {
			res.add(file, fmt.Sprintf("tools.mcp.%d.pack", i), msg)
		}
		// Tool names are joined into "mcp__<server>__<tool>" and a
		// comma-separated --allowedTools: a "__" in the server name or a
		// comma or space in an allow entry could grant other tools.
		if strings.Contains(srv.Server, "__") {
			res.add(file, fmt.Sprintf("tools.mcp.%d.server", i), i18n.Sprintf("server name %q must not contain \"__\"", srv.Server))
		}
		for j, a := range srv.ReadOnly {
			if !validAllowEntry(a) {
				res.add(file, fmt.Sprintf("tools.mcp.%d.read_only.%d", i, j), i18n.Sprintf("read_only entry %q must be one tool name, without commas or spaces", a))
			}
		}
		for j, a := range srv.Allow {
			if !validAllowEntry(a) {
				res.add(file, fmt.Sprintf("tools.mcp.%d.allow.%d", i, j), i18n.Sprintf("allow entry %q must be one tool name, without commas or spaces", a))
			}
		}
	}
	names := map[string]bool{}
	for i, s := range m.Scripts {
		if names[s.Name] {
			res.add(file, fmt.Sprintf("scripts.%d.name", i), i18n.Sprintf("duplicate script name %q", s.Name))
		}
		names[s.Name] = true
		prog := scriptProgram(s.Run)
		if prog == "" {
			continue // `sh -c ...`: the command line itself is the script
		}
		field := fmt.Sprintf("scripts.%d.run", i)
		p, err := inside(mdir, prog)
		if err != nil {
			res.add(file, field, err.Error())
			continue
		}
		if fi, err := os.Stat(p); err != nil || fi.IsDir() {
			res.add(file, field, i18n.Sprintf("script %q not found", prog))
		}
	}
	l.Valid = len(res.Issues) == before
	return l, l.Valid
}

// validAllowEntry reports whether a is a single tool name: not empty, with
// no comma and no whitespace.
func validAllowEntry(a string) bool {
	return a != "" && !strings.Contains(a, ",") && strings.IndexFunc(a, unicode.IsSpace) < 0
}

// resolvePackServer fills an MCP server that names a pack from the pack's
// mcp.json; it returns a problem, or "".
func resolvePackServer(mdir string, srv *MCPServer) string {
	if srv.Pack == "" {
		return ""
	}
	if srv.Command != "" {
		return i18n.T("give either command or pack, not both")
	}
	b, err := os.ReadFile(filepath.Join(mdir, "packs", srv.Pack, "mcp.json"))
	if err != nil {
		return i18n.Sprintf("pack %q isn't installed in this moon (run `moons add <source> --to <moon>`)", srv.Pack)
	}
	var mj struct {
		MCPServers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &mj); err != nil {
		return i18n.Sprintf("pack %q has an invalid mcp.json: %v", srv.Pack, err)
	}
	def, ok := mj.MCPServers[srv.Server]
	if !ok || def.Command == "" {
		return i18n.Sprintf("pack %q has no MCP server %q", srv.Pack, srv.Server)
	}
	srv.Command = def.Command
	if len(srv.Args) == 0 {
		srv.Args = def.Args
	}
	if len(def.Env) > 0 {
		env := map[string]string{}
		for k, v := range def.Env {
			env[k] = v
		}
		for k, v := range srv.Env { // the moon's own values win
			env[k] = v
		}
		srv.Env = env
	}
	return ""
}

// scriptProgram returns the file a script runs, or "" for `sh -c` scripts.
func scriptProgram(run string) string {
	f := strings.Fields(run)
	if len(f) == 0 {
		return ""
	}
	if len(f) >= 2 && (f[0] == "sh" || f[0] == "bash") && f[1] == "-c" {
		return ""
	}
	return f[0]
}

// inside resolves rel against dir and checks that it stays inside dir, also
// after following symbolic links.
func inside(dir, rel string) (string, error) {
	if filepath.IsAbs(rel) {
		return "", i18n.Errorf("path %q must be relative to the moon folder", rel)
	}
	p := filepath.Join(dir, rel)
	if !within(dir, p) {
		return "", i18n.Errorf("path %q is outside the moon folder", rel)
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return p, nil
	}
	if real, err := filepath.EvalSymlinks(p); err == nil && !within(realDir, real) {
		return "", i18n.Errorf("path %q leaves the moon folder through a symbolic link", rel)
	}
	return p, nil
}

func within(dir, p string) bool {
	r, err := filepath.Rel(dir, p)
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}

func checkChannels(res *Result) {
	declared := map[string]bool{}
	for _, c := range res.Settings.Channels {
		declared[c.Name] = true
	}
	for i := range res.Moons {
		l := &res.Moons[i]
		for j, c := range l.Moon.Channels {
			if !declared[c] {
				res.add(l.definition, fmt.Sprintf("channels.%d", j), i18n.Sprintf("channel %q isn't declared in moons.yaml", c))
				l.Valid = false
			}
		}
	}
}

// checkProvider checks what the schema can't say clearly (US-15): a local
// moon needs an endpoint and no auth; other providers take no endpoint.
func checkProvider(file string, m *Moon, res *Result) {
	if m.Provider == "openrouter" { // API key only (US-23)
		if m.Auth != "" && m.Auth != "api_key" {
			res.add(file, "auth", i18n.T("OpenRouter needs an API key: use `auth: api_key` or leave auth out"))
		}
		m.Auth = "api_key"
	}
	if m.Provider == "local" {
		if m.Endpoint == "" {
			res.add(file, "endpoint", i18n.T("a local moon needs `endpoint:`, the URL of an OpenAI-compatible server (for example http://localhost:11434)"))
		}
		if m.Auth != "" && m.Auth != "local" {
			res.add(file, "auth", i18n.T("a local moon takes no `auth:`; leave it out"))
		}
		m.Auth = "local"
		return
	}
	if m.Endpoint != "" {
		res.add(file, "endpoint", i18n.Sprintf("`endpoint:` is only for `provider: local`, not %s", m.Provider))
	}
	if m.Auth == "local" {
		res.add(file, "auth", i18n.Sprintf("`auth: local` is only for `provider: local`, not %s", m.Provider))
	}
}

// checkAccess checks access against the role and every model the moon may
// run on (US-37): write only for a worker, a watcher or an orchestrator at
// most read, and only what the provider's CLI can do. It runs after the
// auth defaults are filled in.
func checkAccess(file string, m *Moon, res *Result) {
	level := m.Access
	if level != provider.AccessRead && level != provider.AccessAsk && level != provider.AccessWrite {
		return // absent, or already refused by the schema
	}
	if m.Role.Builtin() || m.Role == "" {
		checkAccessRole(file, m, res) // a custom role is checked once resolved
	}
	check := func(field, prov, auth string) {
		if slices.Contains(provider.AccessLevels(prov, provider.Mode(auth)), level) {
			return
		}
		can := strings.Join(provider.AccessProviders(level), ", ")
		msg := i18n.Sprintf("%s can't do `access: %s`; use a subscription of %s, or leave access out", prov, level, can)
		if slices.Contains(provider.AccessLevels(prov, provider.ModeSubscription), level) {
			msg = i18n.Sprintf("`access: %s` works only through a subscription CLI (%s), not auth %s", level, can, auth)
		}
		res.Issues = append(res.Issues, Issue{File: file, Field: field, Code: CodeAccessUnsupported, Message: msg})
	}
	check("access", m.Provider, m.Auth)
	for i, f := range m.Fallback {
		check(fmt.Sprintf("fallback.%d", i), f.Provider, f.Auth)
	}
}

var fallbackProviders = []string{"claude", "grok", "opencode", "openai", "gemini", "local", "openrouter"}

// checkFallback checks `fallback:` beyond the schema (US-22): the same
// provider rules as the main model, and no entry equal to the main model or
// another entry. It also fills each entry's provider and auth defaults.
func checkFallback(file string, m *Moon, res *Result) {
	seen := map[string]int{fallbackKey(m.Provider, m.Model, m.Endpoint): -1}
	for i := range m.Fallback {
		field := fmt.Sprintf("fallback.%d", i)
		f := &m.Fallback[i]
		if f.Provider == "" {
			f.Provider = m.Provider
			if f.Auth == "" && f.Provider != "local" {
				f.Auth = m.Auth
			}
			if f.Endpoint == "" && f.Provider == "local" {
				f.Endpoint = m.Endpoint
			}
		}
		if f.Provider == "local" {
			if f.Endpoint == "" {
				res.add(file, field+".endpoint", i18n.T("a local moon needs `endpoint:`, the URL of an OpenAI-compatible server (for example http://localhost:11434)"))
			}
			if f.Auth != "" && f.Auth != "local" {
				res.add(file, field+".auth", i18n.T("a local moon takes no `auth:`; leave it out"))
			}
			f.Auth = "local"
		} else {
			if f.Endpoint != "" {
				res.add(file, field+".endpoint", i18n.Sprintf("`endpoint:` is only for `provider: local`, not %s", f.Provider))
			}
			if f.Auth == "local" {
				res.add(file, field+".auth", i18n.Sprintf("`auth: local` is only for `provider: local`, not %s", f.Provider))
			}
			if f.Auth == "" {
				f.Auth = "subscription"
				if f.Provider == "openrouter" {
					f.Auth = "api_key"
				}
			}
			if f.Provider == "openrouter" && f.Auth != "api_key" {
				res.add(file, field+".auth", i18n.T("OpenRouter needs an API key: use `auth: api_key` or leave auth out"))
			}
		}
		key := fallbackKey(f.Provider, f.Model, f.Endpoint)
		if j, dup := seen[key]; dup {
			if j < 0 {
				res.add(file, field, i18n.T("same as the moon's own model"))
			} else {
				res.add(file, field, i18n.Sprintf("same as fallback.%d", j))
			}
			continue
		}
		seen[key] = i
	}
}

func fallbackKey(provider, model, endpoint string) string {
	return provider + "\x00" + model + "\x00" + endpoint
}

// ParseFallback reads backup models written as "provider" or
// "provider/model" (the model may hold more slashes, e.g.
// "opencode/ollama/qwen3:8b"), for `moons new --fallback` and the wizard.
// A backup on the moon's provider keeps its auth and endpoint; another
// provider uses its subscription login. A local backup needs a local moon
// (it reuses the endpoint); otherwise set it in moon.yaml.
func ParseFallback(specs []string, m Moon) ([]Fallback, error) {
	var out []Fallback
	for _, s := range specs {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		prov, model, _ := strings.Cut(s, "/")
		if !slices.Contains(fallbackProviders, prov) {
			return nil, fmt.Errorf("%s", i18n.Sprintf("backup model %q: unknown provider %q (write provider/model, e.g. opencode/ollama/qwen3:8b)", s, prov))
		}
		f := Fallback{Provider: prov, Model: model}
		switch {
		case prov == "local" && m.Provider != "local":
			return nil, fmt.Errorf("%s", i18n.Sprintf("backup model %q: a local backup needs its endpoint; add it in moon.yaml under fallback", s))
		case prov == "local":
			f.Endpoint = m.Endpoint
		case prov == "openrouter":
			f.Auth = "api_key"
		case prov == m.Provider && m.Auth != "" && m.Auth != "subscription":
			f.Auth = m.Auth
		}
		if len(out) == MaxFallbacks {
			return nil, fmt.Errorf("%s", i18n.Sprintf("at most %d backup models", MaxFallbacks))
		}
		out = append(out, f)
	}
	return out, nil
}

// checkAccessRole refuses an access level the moon's role can't have: write
// only for a worker, and only read for a role limited to read_only (a
// watcher, an orchestrator, a read_only custom role).
func checkAccessRole(file string, m *Moon, res *Result) {
	level := m.Access
	role := m.EffectiveRole()
	limited := role == RoleWatcher || role == RoleOrchestrator || m.Custom != nil && m.Custom.Limited()
	switch {
	case level == provider.AccessWrite && limited:
		res.Issues = append(res.Issues, Issue{File: file, Field: "access", Code: CodeInvalidAccess,
			Message: i18n.Sprintf("`access: write` is only for a worker, not a %s; use read or ask", m.RoleName())})
	case level == provider.AccessAsk && limited:
		res.Issues = append(res.Issues, Issue{File: file, Field: "access", Code: CodeInvalidAccess,
			Message: i18n.Sprintf("a %s may only read: use `access: read` or leave it out", m.RoleName())})
	}
}

// CodeRoleWidens marks a custom role that would give a moon more than its
// base allows (US-34). An unknown role name is CodeInvalidRole.
const CodeRoleWidens = "role_widens"

// checkCustomRoles resolves each moon's custom role from moons.yaml `roles:`
// (US-34). An unknown name makes the moon invalid, and so does a role that
// would give the moon more than its base allows: with a watcher base or
// read_only, every listed tool and script the moon has must be marked
// read_only. A moon without a custom role is left as it was.
func checkCustomRoles(res *Result) {
	for i := range res.Moons {
		l := &res.Moons[i]
		m := &l.Moon
		if m.Role == "" || m.Role.Builtin() || !roleNameRE(string(m.Role)) {
			continue // built-in, or already refused by the schema
		}
		before := len(res.Issues)
		def, ok := res.Settings.Roles[string(m.Role)]
		if !ok {
			res.Issues = append(res.Issues, Issue{File: l.definition, Field: "role", Code: CodeInvalidRole,
				Message: i18n.Sprintf("unknown role %q: use worker, orchestrator or watcher, or a role defined under roles: in moons.yaml", m.Role)})
			l.Valid = false
			continue
		}
		m.Custom = &def
		rfile := res.roleFiles[string(m.Role)]
		if def.Limited() {
			for j, t := range def.Tools {
				srv, tool, _ := strings.Cut(t, "/")
				for _, s := range m.Tools.MCP {
					if s.Server == srv && !slices.Contains(s.ReadOnly, tool) {
						res.Issues = append(res.Issues, Issue{File: rfile, Field: fmt.Sprintf("roles.%s.tools.%d", m.Role, j), Code: CodeRoleWidens,
							Message: i18n.Sprintf("role %s can only read, but %s doesn't mark tool %s of server %s read_only", m.Role, m.Name, tool, srv)})
					}
				}
			}
			for j, name := range def.Scripts {
				for _, s := range m.Scripts {
					if s.Name == name && !s.ReadOnly {
						res.Issues = append(res.Issues, Issue{File: rfile, Field: fmt.Sprintf("roles.%s.scripts.%d", m.Role, j), Code: CodeRoleWidens,
							Message: i18n.Sprintf("role %s can only read, but %s doesn't mark script %s read_only", m.Role, m.Name, name)})
					}
				}
			}
		}
		if m.Access != "" {
			checkAccessRole(l.definition, m, res)
		}
		if len(res.Issues) != before {
			l.Valid = false
		}
	}
}

func roleNameRE(s string) bool {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') }) < 0
}

// checkFixes refuses a `watch:` fix that can't run (US-36): one on
// secret_leak, which pauses instead, and a fixing moon that isn't a valid
// worker able to change files. A refused rule is dropped, so no alert
// starts a fix it names.
func checkFixes(res *Result) {
	for _, rule := range slices.Sorted(maps.Keys(res.Settings.Watch)) {
		w := res.Settings.Watch[rule]
		if w.Fix == nil {
			continue
		}
		file, field := res.watchFiles[rule], "watch."+rule+".fix"
		msg := ""
		if !slices.Contains(FixRules, rule) {
			msg = i18n.Sprintf("%s can't start a fix: a leaked secret pauses the moon instead; fixes are for %s", rule, strings.Join(FixRules, ", "))
		} else if l, ok := res.Find(w.Fix.Moon); !ok {
			msg = i18n.Sprintf("there is no moon named %s", w.Fix.Moon)
		} else if !l.Valid {
			msg = i18n.Sprintf("%s has an invalid moon file (run `moons validate`)", w.Fix.Moon)
		} else if !FixerOK(l.Moon) {
			msg = i18n.Sprintf("%s can't fix: a fix needs a worker with `access: ask` or `write` whose role may change files", w.Fix.Moon)
		}
		if msg != "" {
			res.Issues = append(res.Issues, Issue{File: file, Field: field, Code: CodeInvalidFix, Message: msg})
			delete(res.Settings.Watch, rule)
		}
	}
}

// FixerOK reports whether m may run a fix task: a worker (or a custom role
// on a worker base that isn't read_only) whose access lets it change files.
func FixerOK(m Moon) bool {
	if m.Access != provider.AccessAsk && m.Access != provider.AccessWrite {
		return false
	}
	return m.EffectiveRole() == RoleWorker && (m.Custom == nil || !m.Custom.Limited())
}
