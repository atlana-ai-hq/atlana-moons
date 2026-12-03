package cli

import (
	"context"
	"slices"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/localapi"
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
