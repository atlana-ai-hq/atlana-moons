package moonspec

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// ErrExists means a moon file is already there and overwriting wasn't allowed.
var ErrExists = i18n.Sentinel("a moon with that name already exists")

// InvalidError lists why a moon couldn't be written.
type InvalidError struct{ Issues []Issue }

func (e *InvalidError) Error() string {
	var b []string
	for _, is := range e.Issues {
		msg := is.Message
		if is.Code != "" {
			msg = is.Code + ": " + msg
		}
		if is.Field != "" {
			msg = is.Field + ": " + msg
		}
		b = append(b, msg)
	}
	return i18n.Sprintf("the moon isn't valid: %s", strings.Join(b, "; "))
}

// File is <root>/moons/<name>/moon.yaml.
func File(root, name string) string { return filepath.Join(root, "moons", name, "moon.yaml") }

// moonYAML is what Write puts in a file: only the fields that are set, in
// the order the docs use (US-10).
type moonYAML struct {
	APIVersion string     `yaml:"apiVersion"`
	Name       string     `yaml:"name"`
	Provider   string     `yaml:"provider"`
	Auth       string     `yaml:"auth,omitempty"`
	Endpoint   string     `yaml:"endpoint,omitempty"`
	Model      string     `yaml:"model,omitempty"`
	Lead       bool       `yaml:"lead,omitempty"`
	Role       Role       `yaml:"role,omitempty"`
	Access     string     `yaml:"access,omitempty"`
	Context    ctxYAML    `yaml:"context"`
	Goals      Goals      `yaml:"goals"`
	Channels   []string   `yaml:"channels,omitempty"`
	Budget     *Budget    `yaml:"budget,omitempty"`
	Fallback   []Fallback `yaml:"fallback,omitempty"`
}

type ctxYAML struct {
	MaxTokens int     `yaml:"max_tokens"`
	CompactAt float64 `yaml:"compact_at,omitempty"`
}

// Marshal renders a new moon (no skills, tools or scripts yet) as YAML.
func Marshal(m Moon) ([]byte, error) {
	y := moonYAML{
		APIVersion: APIVersion, Name: m.Name, Provider: m.Provider, Endpoint: m.Endpoint, Model: m.Model, Lead: m.Lead, Role: m.Role, Access: m.Access,
		Context: ctxYAML{MaxTokens: m.Context.MaxTokens, CompactAt: m.Context.CompactAt},
		Goals:   m.Goals, Channels: m.Channels, Fallback: m.Fallback,
	}
	if m.Auth != "" && m.Auth != "subscription" && m.Auth != "local" {
		y.Auth = m.Auth
	}
	if y.Goals.Tasks == nil {
		y.Goals.Tasks = []string{}
	}
	if m.Budget.MaxTokensPerSession > 0 {
		y.Budget = &Budget{MaxTokensPerSession: m.Budget.MaxTokensPerSession}
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(y); err != nil {
		return nil, err
	}
	return b.Bytes(), enc.Close()
}

// Write validates a new moon and writes it to <root>/moons/<name>/moon.yaml.
// The file is checked against the schema before it replaces anything; an
// existing file is replaced only with overwrite (else ErrExists). Channels
// must be declared in the root's moons.yaml (declared lists them).
func Write(root string, m Moon, declared []string, overwrite bool) (string, error) {
	sch, _, err := schemas()
	if err != nil {
		return "", err
	}
	file := File(root, m.Name)
	if !overwrite {
		if _, err := os.Stat(file); err == nil {
			return file, ErrExists
		}
	}
	b, err := Marshal(m)
	if err != nil {
		return "", err
	}
	known := map[string]bool{}
	for _, c := range declared {
		known[c] = true
	}
	res := &Result{}
	for i, c := range m.Channels {
		if !known[c] {
			res.add(file, fmt.Sprintf("channels.%d", i), i18n.Sprintf("channel %s isn't declared in moons.yaml", c))
		}
	}
	dir := filepath.Dir(file)
	_, statErr := os.Stat(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if statErr != nil { // made here: don't leave an empty moon folder behind on failure
		defer func() {
			if _, err := os.Stat(file); err != nil {
				os.Remove(dir)
			}
		}()
	}
	tmp, err := os.CreateTemp(dir, ".moon-*.yaml")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	var check Moon
	ok := decode(tmp.Name(), sch, &check, res)
	checkFallback(tmp.Name(), &check, res)
	checkAccess(tmp.Name(), withDefaultAuth(check), res)
	if !ok || len(res.Issues) > 0 {
		for i := range res.Issues {
			res.Issues[i].File = file
		}
		return file, &InvalidError{Issues: res.Issues}
	}
	if err := os.Rename(tmp.Name(), file); err != nil {
		return "", err
	}
	return file, nil
}

// withDefaultAuth is m with the auth Load would give it.
func withDefaultAuth(m Moon) *Moon {
	if m.Auth == "" {
		switch m.Provider {
		case "local":
			m.Auth = "local"
		case "openrouter":
			m.Auth = "api_key"
		default:
			m.Auth = "subscription"
		}
	}
	return &m
}

// IsInvalid reports whether err is an *InvalidError.
func IsInvalid(err error) bool {
	var ie *InvalidError
	return errors.As(err, &ie)
}

// CheckDir validates the moon in dir (dir/moon.yaml, its skills, scripts
// and packs) as Load would, plus that its channels are among declared. It
// never writes. Used before installing a moon from a source (US-11).
func CheckDir(dir string, declared []string) (Loaded, []Issue) {
	res := &Result{}
	if _, _, err := schemas(); err != nil {
		res.add(dir, "", err.Error())
		return Loaded{}, res.Issues
	}
	file := filepath.Join(dir, "moon.yaml")
	if _, err := os.Stat(file); err != nil {
		res.add(file, "", i18n.T("no moon.yaml here"))
		return Loaded{}, res.Issues
	}
	l, _ := loadMoon(file, dir, SourcePath, res)
	known := map[string]bool{}
	for _, c := range declared {
		known[c] = true
	}
	for i, c := range l.Moon.Channels {
		if !known[c] {
			res.add(file, fmt.Sprintf("channels.%d", i), i18n.Sprintf("channel %s isn't declared in moons.yaml", c))
		}
	}
	l.Valid = len(res.Issues) == 0
	return l, res.Issues
}
