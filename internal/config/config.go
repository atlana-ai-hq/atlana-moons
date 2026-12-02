// Package config keeps the user's global settings in
// <config dir>/atlana-moons/config.json. It never holds secrets: API keys live
// in the OS keychain and subscription logins stay with each provider's CLI.
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// Config is the global settings file.
type Config struct {
	V int `json:"v"`
	// Disabled lists providers turned off with `moons logout`.
	Disabled []string `json:"disabled,omitempty"`
}

// Path returns the config file under dir (the OS config directory).
func Path(dir string) string { return filepath.Join(dir, "atlana-moons", "config.json") }

// Load reads the config; a missing file is an empty config.
func Load(path string) (Config, error) {
	c := Config{V: 1}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	return c, nil
}

// Save writes the config with owner-only permissions.
func Save(path string, c Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	c.V = 1
	sort.Strings(c.Disabled)
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// IsDisabled reports whether provider was turned off.
func (c Config) IsDisabled(provider string) bool {
	for _, p := range c.Disabled {
		if p == provider {
			return true
		}
	}
	return false
}

// SetDisabled turns provider off (true) or on (false).
func (c *Config) SetDisabled(provider string, off bool) {
	out := c.Disabled[:0:0]
	for _, p := range c.Disabled {
		if p != provider {
			out = append(out, p)
		}
	}
	if off {
		out = append(out, provider)
	}
	c.Disabled = out
}
