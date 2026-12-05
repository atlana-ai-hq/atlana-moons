package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/fallback"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/localapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

// Local models (US-15): a `provider: local` moon has its own endpoint, so its
// driver is made per moon instead of coming from drivers().

func (a *App) localDriver(endpoint string) *localapi.Driver {
	return &localapi.Driver{Endpoint: endpoint, HTTP: a.Env.HTTP, Getenv: a.Env.Getenv}
}

// driverFor returns the driver a moon runs on: its endpoint's for a local
// moon, else the one for its provider and auth.
func (a *App) driverFor(drivers map[string]provider.Driver, m moonspec.Moon) (provider.Driver, bool) {
	if m.Provider == "local" {
		if m.Endpoint == "" {
			return nil, false
		}
		return a.localDriver(m.Endpoint), true
	}
	d, ok := drivers[m.Provider+"/"+m.Auth]
	return d, ok
}

// localEndpoints lists the endpoints of the valid local moons, in order.
func (a *App) localEndpoints() []string {
	res, err := moonspec.Load(a.roots(""))
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range res.Moons {
		if l.Valid && l.Moon.Provider == "local" && !slices.Contains(out, l.Moon.Endpoint) {
			out = append(out, l.Moon.Endpoint)
		}
	}
	return out
}

// localStatuses checks every local endpoint the moons use.
func (a *App) localStatuses() []provider.Status {
	var out []provider.Status
	for _, e := range a.localEndpoints() {
		st, _ := a.localDriver(e).Check(context.Background())
		out = append(out, st)
	}
	return out
}

// endpointApprover lets a moon's non-local endpoint get its transcript and
// LOCAL_API_KEY only after the operator approved that URL (US-19). The
// approval is stored per project and moon in the user's data dir, beside the
// script and MCP approvals, keyed by the endpoint URL, and asked through the
// same approver (TUI or attached clients).
func (a *App) endpointApprover(moon string, approve scripts.Approver) func(context.Context, string, bool) (bool, error) {
	st := &scripts.UserApprovals{DataDir: a.Env.DataDir, Project: a.Env.Cwd, File: scripts.EndpointLockFile}
	return func(ctx context.Context, endpoint string, ask bool) (bool, error) {
		sum := sha256.Sum256([]byte(endpoint))
		hash := "sha256:" + hex.EncodeToString(sum[:])
		known, err := st.LoadApprovals(moon)
		if err != nil {
			return false, err
		}
		if known[endpoint] == hash {
			return true, nil
		}
		if !ask || approve == nil {
			return false, nil
		}
		ok, err := approve(ctx, scripts.Request{Moon: moon, Endpoint: endpoint, Hash: hash})
		if err != nil || !ok {
			return false, err
		}
		known[endpoint] = hash
		_ = st.SaveApprovals(moon, known) // approved for this session either way
		return true, nil
	}
}

// withFallback wraps a moon's driver with its backup models (US-22). An
// entry whose provider and auth have no driver is skipped with a warning.
func (a *App) withFallback(drivers map[string]provider.Driver, m moonspec.Moon, main provider.Driver, local func(*localapi.Driver)) provider.Driver {
	if len(m.Fallback) == 0 {
		return main
	}
	entries := []fallback.Entry{{Label: modelLabel(m.Provider, m.Model), Driver: main}}
	for i, f := range m.Fallback {
		spec := m
		spec.Provider, spec.Auth, spec.Model, spec.Endpoint = f.Provider, f.Auth, f.Model, f.Endpoint
		d, ok := a.driverFor(drivers, spec)
		if !ok {
			fmt.Fprintln(a.Stderr, i18n.Sprintf("%s: skipping fallback.%d: provider %s with auth %s isn't supported yet", m.Name, i, f.Provider, f.Auth))
			continue
		}
		if ld, ok := d.(*localapi.Driver); ok && local != nil {
			local(ld)
		}
		entries = append(entries, fallback.Entry{Label: modelLabel(f.Provider, f.Model), Model: f.Model, Driver: d})
	}
	if len(entries) == 1 {
		return main
	}
	return &fallback.Driver{Entries: entries}
}

// modelLabel names a model in notes and usage: "opencode ollama/qwen3:8b",
// or the provider alone when the moon uses its default model.
func modelLabel(provider, model string) string {
	if model == "" {
		return provider
	}
	return provider + " " + model
}
