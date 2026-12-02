package httpapi

import (
	"errors"

	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// CheckKey is the offline Check of the API-key drivers: it only looks for a
// key in the keychain or the env, and never shows it.
func CheckKey(d provider.KeyDriver, keys *auth.Keys) provider.Status {
	st := provider.Status{Provider: d.Provider(), Driver: d.ID(), Mode: provider.ModeAPIKey}
	_, src, err := orEmpty(keys).Get(d.Account())
	var pe *provider.Error
	switch {
	case err == nil:
		st.State, st.Plan = provider.StateConnected, string(src)
	case errors.As(err, &pe):
		st.State, st.Hint = provider.StateError, pe.Message
	default:
		st.State = provider.StateNotLoggedIn
		st.Hint = i18n.Sprintf("run `moons login --api-key %s`, or set %s", d.Account(), auth.EnvVars[d.Account()])
	}
	return st
}

// Key reads the driver's key at call time.
func Key(d provider.KeyDriver, keys *auth.Keys) (string, error) {
	key, _, err := orEmpty(keys).Get(d.Account())
	if err == nil {
		return key, nil
	}
	var pe *provider.Error
	if errors.As(err, &pe) {
		return "", pe
	}
	return "", &provider.Error{Code: provider.CodeInvalidAPIKey, Message: i18n.Sprintf("no %s API key: run `moons login --api-key %s`", d.Account(), d.Account())}
}

func orEmpty(k *auth.Keys) *auth.Keys {
	if k == nil {
		return &auth.Keys{}
	}
	return k
}
