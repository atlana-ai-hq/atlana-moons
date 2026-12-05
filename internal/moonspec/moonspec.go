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
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"gopkg.in/yaml.v3"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec/schema"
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
	Endpoint string   `yaml:"endpoint" json:"endpoint,omitempty"`
	Lead     bool     `yaml:"lead" json:"lead,omitempty"`
	Context  Context  `yaml:"context" json:"context"`
	Goals    Goals    `yaml:"goals" json:"goals"`
	Skills   []string `yaml:"skills" json:"skills,omitempty"`
	Tools    Tools    `yaml:"tools" json:"tools,omitempty"`
	Scripts  []Script `yaml:"scripts" json:"scripts,omitempty"`
	Channels []string `yaml:"channels" json:"channels,omitempty"`
	Budget   Budget   `yaml:"budget" json:"budget,omitempty"`
	// Fallback lists backup models tried in order when the model fails
	// with an error another model can fix (US-22). It is checked by the
	// loader, not the schema: atlana's moons/v1 schema has no such field yet.
	Fallback []Fallback `yaml:"fallback" json:"fallback,omitempty"`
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
}

// Script is a declared token-saving script.
type Script struct {
	Name           string `yaml:"name" json:"name"`
	Run            string `yaml:"run" json:"run"`
	When           string `yaml:"when" json:"when,omitempty"`
	TimeoutS       int    `yaml:"timeout_s" json:"timeout_s"`
	MaxOutputBytes int    `yaml:"max_output_bytes" json:"max_output_bytes"`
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
	// Constellations are the catalogues of shared moons and packs (US-17,
	// US-18): github: sources, searched in order; none means the public one.
	Constellations Catalogues `yaml:"constellations" json:"constellations,omitempty"`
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
		loadSettings(dir, res)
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
	sort.Slice(res.Moons, func(i, j int) bool { return res.Moons[i].Moon.Name < res.Moons[j].Moon.Name })
	return res, nil
}

func (r *Result) add(file, field, msg string) {
	r.Issues = append(r.Issues, Issue{File: file, Field: field, Message: msg})
}

// decode parses YAML, validates it against sch and decodes it into out.
func decode(file string, sch *jsonschema.Schema, out any, res *Result) bool {
	return decodeExtra(file, sch, out, res, nil)
}

// decodeExtra is decode that first removes the top-level keys in extra
// from what the schema sees, and stores their raw values in extra: fields
// moons reads before atlana's schema knows them (US-22 `fallback`).
func decodeExtra(file string, sch *jsonschema.Schema, out any, res *Result, extra map[string]any) bool {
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
	if top, ok := doc.(map[string]any); ok {
		// Providers moons knows before atlana's schema does (US-23) are
		// checked as "openai" (an API-key provider) by the schema, then by
		// checkProvider; the struct still gets the real name.
		if sch == moonSch {
			if p, _ := top["provider"].(string); slices.Contains(extraProviders, p) {
				top["provider"] = "openai"
			}
		}
		for k := range extra {
			if v, has := top[k]; has {
				extra[k] = v
				delete(top, k)
			}
		}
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

func loadSettings(dir string, res *Result) {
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
}

func loadMoon(file, mdir string, src Source, res *Result) (Loaded, bool) {
	sch, _, _ := schemas()
	before := len(res.Issues)
	l := Loaded{Dir: mdir, Source: src, definition: file}
	extra := map[string]any{"fallback": nil}
	decodeExtra(file, sch, &l.Moon, res, extra)
	m := &l.Moon
	checkProvider(file, m, res)
	checkFallback(file, m, extra["fallback"], res)
	if m.Auth == "" {
		m.Auth = "subscription"
	}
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

var (
	fallbackKeys      = []string{"provider", "auth", "model", "endpoint"}
	fallbackProviders = []string{"claude", "grok", "opencode", "openai", "gemini", "local", "openrouter"}
	// extraProviders are known to moons but not yet to atlana's schema.
	extraProviders = []string{"openrouter"}
	fallbackAuths     = []string{"subscription", "api_key", "local"}
	endpointRE        = regexp.MustCompile(`^https?://[^\s]+$`)
)

// checkFallback checks `fallback:` the way the schema checks the main
// model (US-22): known keys and values, local needs an endpoint, at most
// MaxFallbacks entries, no entry equal to the main model or another entry.
// It also fills each entry's provider and auth defaults.
func checkFallback(file string, m *Moon, raw any, res *Result) {
	if raw == nil {
		m.Fallback = nil
		return
	}
	list, ok := raw.([]any)
	if !ok {
		res.add(file, "fallback", i18n.T("`fallback:` must be a list of backup models"))
		m.Fallback = nil
		return
	}
	if len(list) > MaxFallbacks {
		res.add(file, "fallback", i18n.Sprintf("at most %d backup models", MaxFallbacks))
	}
	seen := map[string]int{fallbackKey(m.Provider, m.Model, m.Endpoint): -1}
	for i, item := range list {
		field := fmt.Sprintf("fallback.%d", i)
		obj, ok := item.(map[string]any)
		if !ok {
			res.add(file, field, i18n.T("each backup model is a map with provider, auth, model or endpoint"))
			continue
		}
		for k, v := range obj {
			if !slices.Contains(fallbackKeys, k) {
				res.add(file, field+"."+k, i18n.Sprintf("unknown field %q", k))
				continue
			}
			if _, isStr := v.(string); !isStr {
				res.add(file, field+"."+k, i18n.T("must be a string"))
			}
		}
		if i >= len(m.Fallback) {
			continue
		}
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
		if !slices.Contains(fallbackProviders, f.Provider) {
			res.add(file, field+".provider", i18n.Sprintf("unknown provider %q", f.Provider))
		}
		if f.Provider == "local" {
			if f.Endpoint == "" {
				res.add(file, field+".endpoint", i18n.T("a local moon needs `endpoint:`, the URL of an OpenAI-compatible server (for example http://localhost:11434)"))
			} else if !endpointRE.MatchString(f.Endpoint) {
				res.add(file, field+".endpoint", i18n.T("must be an http:// or https:// URL"))
			}
			if f.Auth != "" && f.Auth != "local" {
				res.add(file, field+".auth", i18n.T("a local moon takes no `auth:`; leave it out"))
			}
			f.Auth = "local"
		} else {
			if f.Endpoint != "" {
				res.add(file, field+".endpoint", i18n.Sprintf("`endpoint:` is only for `provider: local`, not %s", f.Provider))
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
			if !slices.Contains(fallbackAuths, f.Auth) || f.Auth == "local" {
				res.add(file, field+".auth", i18n.Sprintf("unknown auth %q", f.Auth))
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
