package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"github.com/atlana-ai-hq/atlana-moons/internal/config"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// validateTimeout bounds the test call, retries included.
const validateTimeout = 60 * time.Second

// keyDriver finds the API-key driver for a name: the account ("anthropic",
// "xai") or the provider ("claude", "grok").
func (a *App) keyDriver(name string) provider.KeyDriver {
	for _, d := range a.drivers() {
		if kd, ok := d.(provider.KeyDriver); ok && (kd.Account() == name || kd.Provider() == name) {
			return kd
		}
	}
	return nil
}

func (a *App) keyNames() string {
	var names []string
	for _, d := range a.drivers() {
		if kd, ok := d.(provider.KeyDriver); ok {
			names = append(names, kd.Account())
		}
	}
	return strings.Join(names, ", ")
}

func (a *App) keys() *auth.Keys {
	if a.Env.Keys == nil {
		return &auth.Keys{}
	}
	return a.Env.Keys
}

// loginAPIKey reads a key with no echo, checks it with a call that spends no
// tokens, and only then stores it in the keychain. The key is never printed,
// written to a file or put in argv, and its buffer is zeroed afterwards.
func (a *App) loginAPIKey(name string) int {
	d := a.keyDriver(name)
	if d == nil {
		a.errorf(i18n.Sprintf("no API-key driver for %q (known: %s)", name, a.keyNames()))
		return ExitInvalid
	}
	fmt.Fprint(a.Stderr, i18n.Sprintf("%s API key (input is hidden): ", d.Account()))
	key, err := readSecret(a.Stdin)
	fmt.Fprintln(a.Stderr)
	defer clear(key)
	if err != nil {
		a.errorf(i18n.Sprintf("can't read the key: %v", err))
		return ExitError
	}
	if len(key) == 0 {
		a.errorf(i18n.T("no key entered"))
		return ExitInvalid
	}

	ctx, cancel := context.WithTimeout(context.Background(), validateTimeout)
	defer cancel()
	if err := d.Validate(ctx, string(key)); err != nil {
		msg := err.Error()
		var pe *provider.Error
		if errors.As(err, &pe) {
			msg = pe.Message
		}
		a.errorf(i18n.Sprintf("%s rejected the key: %s", d.Account(), auth.Redact(msg, string(key))))
		return ExitError
	}
	if err := a.keys().Set(d.Account(), string(key)); err != nil {
		a.errorf(auth.Redact(err.Error(), string(key)))
		return ExitError
	}
	// Saving a key turns the provider back on after `moons logout`.
	if cfg, err := config.Load(a.configPath()); err == nil && cfg.IsDisabled(d.Provider()) {
		cfg.SetDisabled(d.Provider(), false)
		_ = config.Save(a.configPath(), cfg)
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("the %s API key works and is saved in the OS keychain", d.Account()))
	return ExitOK
}

// readSecret reads one line. On a terminal nothing is echoed; otherwise (pipes,
// tests) the line is read as is.
func readSecret(in io.Reader) ([]byte, error) {
	if in == nil {
		return nil, io.ErrUnexpectedEOF
	}
	if f, ok := in.(*os.File); ok && term.IsTerminal(f.Fd()) {
		b, err := term.ReadPassword(f.Fd())
		return trimSecret(b), err
	}
	line, err := bufio.NewReader(in).ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		clear(line)
		return nil, err
	}
	return trimSecret(line), nil
}

// trimSecret trims spaces in place, so the caller can still zero the buffer.
func trimSecret(b []byte) []byte {
	start, end := 0, len(b)
	for start < end && (b[start] == ' ' || b[start] == '\t' || b[start] == '\r' || b[start] == '\n') {
		start++
	}
	for end > start && (b[end-1] == ' ' || b[end-1] == '\t' || b[end-1] == '\r' || b[end-1] == '\n') {
		end--
	}
	return b[start:end]
}

// removeKeys deletes the API keys of a provider on logout. A missing key or
// keychain is not an error: there is nothing to remove.
func (a *App) removeKeys(providerName string) {
	for _, d := range a.drivers() {
		kd, ok := d.(provider.KeyDriver)
		if !ok || kd.Provider() != providerName {
			continue
		}
		var pe *provider.Error
		if err := a.keys().Delete(kd.Account()); err != nil && !(errors.As(err, &pe) && pe.Code == provider.CodeKeychainUnavailable) {
			a.errorf(err.Error())
		}
	}
}
