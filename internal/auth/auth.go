// Package auth stores API keys in the OS keychain, with env var fallback for
// CI and headless use. Keys never touch files, argv or logs: the keychain
// backend talks to the OS store (macOS `security` reads the key on stdin), and
// Redact scrubs anything that looks like a key from text before it is shown.
package auth

import (
	"errors"
	"log/slog"
	"regexp"
	"strings"

	"github.com/zalando/go-keyring"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Service is the keychain service name; the account is the API ("anthropic", "xai").
const Service = "atlana-moons"

// ErrNotFound means no key is stored and none is in the environment.
var ErrNotFound = errors.New("no API key")

// Backend is a secret store. Tests use a fake; only System is real.
type Backend interface {
	Get(service, account string) (string, error) // ErrNotFound when missing
	Set(service, account, secret string) error
	Delete(service, account string) error // ErrNotFound when missing
}

// System is the OS keychain (macOS Keychain, Secret Service, Windows
// Credential Manager) through go-keyring.
func System() Backend { return systemBackend{} }

type systemBackend struct{}

func (systemBackend) Get(s, a string) (string, error) {
	v, err := keyring.Get(s, a)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotFound
	}
	return v, err
}

func (systemBackend) Set(s, a, secret string) error { return keyring.Set(s, a, secret) }

func (systemBackend) Delete(s, a string) error {
	err := keyring.Delete(s, a)
	if errors.Is(err, keyring.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// EnvVars are the env var fallbacks per account.
var EnvVars = map[string]string{
	"anthropic":  "ANTHROPIC_API_KEY",
	"xai":        "XAI_API_KEY",
	"openai":     "OPENAI_API_KEY",
	"gemini":     "GEMINI_API_KEY",
	"openrouter": "OPENROUTER_API_KEY",
	"local":      "LOCAL_API_KEY",
}

// Source tells where a key came from.
type Source string

const (
	SourceKeychain Source = "keychain"
	SourceEnv      Source = "env"
)

// Keys reads and writes API keys. A nil Backend behaves as an unavailable
// keychain; a nil Getenv disables the env fallback.
type Keys struct {
	Backend Backend
	Getenv  func(string) string
}

// Unavailable is the keychain_unavailable error. The cause is dropped on
// purpose: backend errors may echo what they were given.
func Unavailable() *provider.Error {
	return &provider.Error{Code: provider.CodeKeychainUnavailable, Message: i18n.T("API keys need a keychain; use subscription mode")}
}

// Get returns the key for account: the keychain first, then the env var.
// It returns ErrNotFound, or a keychain_unavailable *provider.Error when the
// keychain can't be read and no env var is set.
func (k *Keys) Get(account string) (string, Source, error) {
	unavailable := k.Backend == nil
	if k.Backend != nil {
		v, err := k.Backend.Get(Service, account)
		switch {
		case err == nil && v != "":
			return v, SourceKeychain, nil
		case err != nil && !errors.Is(err, ErrNotFound):
			unavailable = true
		}
	}
	if k.Getenv != nil {
		if v := strings.TrimSpace(k.Getenv(EnvVars[account])); v != "" && EnvVars[account] != "" {
			return v, SourceEnv, nil
		}
	}
	if unavailable {
		return "", "", Unavailable()
	}
	return "", "", ErrNotFound
}

// Set stores the key for account in the keychain.
func (k *Keys) Set(account, key string) error {
	if k.Backend == nil || k.Backend.Set(Service, account, key) != nil {
		return Unavailable()
	}
	return nil
}

// Delete removes the key for account; a missing key is not an error.
func (k *Keys) Delete(account string) error {
	if k.Backend == nil {
		return Unavailable()
	}
	if err := k.Backend.Delete(Service, account); err != nil && !errors.Is(err, ErrNotFound) {
		return Unavailable()
	}
	return nil
}

var keyRE = regexp.MustCompile(`(?i)(sk-ant-[A-Za-z0-9_\-]{4,}|xai-[A-Za-z0-9_\-]{4,}|bearer\s+[A-Za-z0-9._~+/=\-]{4,}|x-api-key:\s*\S+)`)

// Redact replaces anything that looks like an API key, and every given
// secret, with "[redacted]".
func Redact(s string, secrets ...string) string {
	for _, sec := range secrets {
		if len(sec) >= 4 {
			s = strings.ReplaceAll(s, sec, "[redacted]")
		}
	}
	return keyRE.ReplaceAllString(s, "[redacted]")
}

// LogOptions are slog handler options that redact keys from string values.
func LogOptions() *slog.HandlerOptions {
	return &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		switch a.Value.Kind() {
		case slog.KindString:
			a.Value = slog.StringValue(Redact(a.Value.String()))
		case slog.KindAny:
			if err, ok := a.Value.Any().(error); ok {
				a.Value = slog.StringValue(Redact(err.Error()))
			}
		}
		return a
	}}
}
