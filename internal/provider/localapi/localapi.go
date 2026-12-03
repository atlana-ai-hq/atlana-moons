// Package localapi reaches a local model server that speaks the
// OpenAI-compatible chat API (Ollama, LM Studio, llama.cpp, vLLM) at the
// moon's `endpoint:` (US-15). No login: a key is sent only if LOCAL_API_KEY
// is set. Plain http is allowed only for loopback and private addresses.
// Chat-only, like the API-key drivers: no MCP tools.
package localapi

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/httpapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/openaiwire"
)

// CheckTimeout bounds the /models call of Check; Ollama can take a few
// seconds to answer when it wakes up.
const CheckTimeout = 5 * time.Second

// Driver is the local-api driver for one endpoint.
type Driver struct {
	Endpoint string // the moon's endpoint, e.g. http://localhost:11434
	HTTP     *http.Client
	Getenv   func(string) string // LOCAL_API_KEY; nil sends no key
	Sleep    httpapi.Sleep       // retry wait; nil sleeps for real
}

// ID implements provider.Driver.
func (d *Driver) ID() string { return "local-api" }

// Provider implements provider.Driver.
func (d *Driver) Provider() string { return "local" }

// Mode is provider.ModeLocal.
func (d *Driver) Mode() provider.Mode { return provider.ModeLocal }

// Base returns the endpoint's /v1 URL, or an error when it isn't allowed.
func Base(endpoint string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.Sprintf("%q isn't an http(s) URL", endpoint)}
	}
	if u.Scheme == "http" && !private(u.Hostname()) {
		return "", &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.Sprintf("%s isn't a local or private address; use https", u.Host)}
	}
	p := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(p, "/v1") {
		p += "/v1"
	}
	u.Path, u.RawQuery, u.Fragment = p, "", ""
	return u.String(), nil
}

// private reports whether host is loopback, a private or link-local address,
// or a name that only resolves on this machine or network.
func private(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

func (d *Driver) key() string {
	if d.Getenv == nil {
		return ""
	}
	return strings.TrimSpace(d.Getenv("LOCAL_API_KEY"))
}

func (d *Driver) client() *httpapi.Client {
	return &httpapi.Client{HTTP: d.HTTP, Sleep: d.Sleep, Classify: openaiwire.Classify, Secret: d.key()}
}

// Models lists the endpoint's models (GET /v1/models), sorted.
func (d *Driver) Models(ctx context.Context) ([]string, error) {
	base, err := Base(d.Endpoint)
	if err != nil {
		return nil, err
	}
	hc := d.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, err
	}
	if k := d.key(); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("%s answered %s", base, resp.Status)
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, i18n.Errorf("%s didn't return a model list", base)
	}
	var out []string
	for _, m := range list.Data {
		out = append(out, m.ID)
	}
	sort.Strings(out)
	return out, nil
}

// Check implements provider.Driver: it lists the models with a short
// timeout. An endpoint that doesn't answer is a status, not an error.
func (d *Driver) Check(ctx context.Context) (provider.Status, error) {
	st := provider.Status{Provider: "local", Driver: d.ID(), Mode: provider.ModeLocal}
	if _, err := Base(d.Endpoint); err != nil {
		st.State, st.Hint = provider.StateError, err.(*provider.Error).Message
		return st, nil
	}
	ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()
	models, err := d.Models(ctx)
	if err != nil {
		st.State = provider.StateUnreachable
		st.Hint = i18n.Sprintf("%s isn't answering; start the server (for example `ollama serve`)", d.Endpoint)
		return st, nil
	}
	st.State, st.Version = provider.StateConnected, d.Endpoint
	st.Plan = ModelsText(models)
	return st, nil
}

// ModelsText is "3 models: a, b, c" (at most 5 named).
func ModelsText(models []string) string {
	if len(models) == 0 {
		return i18n.T("no models (pull one first, e.g. `ollama pull llama3.2`)")
	}
	shown := models
	if len(shown) > 5 {
		shown = append(append([]string{}, shown[:5]...), "…")
	}
	return i18n.Sprintf("%d model(s): %s", len(models), strings.Join(shown, ", "))
}

// Estimate guesses usage when the server sent none: about 4 characters per
// token. It is marked Estimated.
func Estimate(req provider.Request, reply string) provider.Usage {
	n := utf8.RuneCountInString(req.System)
	for _, m := range req.Messages {
		n += utf8.RuneCountInString(m.Text)
	}
	return provider.Usage{In: (n + 3) / 4, Out: (utf8.RuneCountInString(reply) + 3) / 4, Estimated: true}
}

// Stream implements provider.Driver. A moon with no model uses the first
// model the server lists.
func (d *Driver) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	base, err := Base(d.Endpoint)
	if err != nil {
		return nil, err
	}
	model := ""
	if req.Model == "" {
		mctx, cancel := context.WithTimeout(ctx, CheckTimeout)
		models, err := d.Models(mctx)
		cancel()
		if err != nil || len(models) == 0 {
			return nil, &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.Sprintf("no model set and %s lists none; set `model:` in moon.yaml", d.Endpoint)}
		}
		model = models[0]
	}
	return openaiwire.Call{Client: d.client(), URL: base + "/chat/completions", Key: d.key(), Name: "local", Model: model, NoUsage: Estimate}.Stream(ctx, req)
}
