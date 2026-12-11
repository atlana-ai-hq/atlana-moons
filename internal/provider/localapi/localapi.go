// Package localapi reaches a local model server that speaks the
// OpenAI-compatible chat API (Ollama, LM Studio, llama.cpp, vLLM) at the
// moon's `endpoint:` (US-15). No login: a key is sent only if LOCAL_API_KEY
// is set. Plain http is allowed only for loopback and private addresses.
// MCP tools go to the model through the API's tool calling (basalto US-13);
// a model that rejects tools makes the moon fall back to recall.
//
// US-19: an endpoint comes from moon.yaml, which may be untrusted (an
// installed moon). The transcript and LOCAL_API_KEY go only to a local
// endpoint (loopback, private or link-local, checked on the address actually
// dialed, so a name can't be rebound to a public address) or to one the
// operator approved. Redirects are never followed.
package localapi

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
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
	// Approve decides whether a non-local endpoint may get the transcript
	// and LOCAL_API_KEY. With ask false it only reports a stored approval;
	// with ask true it may ask the operator. nil refuses every non-local
	// endpoint.
	Approve func(ctx context.Context, endpoint string, ask bool) (bool, error)

	once    sync.Once
	guarded *http.Client // local endpoints: private addresses only, no redirects
	open    *http.Client // approved endpoints: no redirects
}

// lookupIP resolves a host for the dial check; tests replace it.
var lookupIP = net.DefaultResolver.LookupIPAddr

// Local reports whether endpoint names a local host (loopback, private or
// link-local address, localhost, or a .local/.internal name), which needs no
// approval. A name is still checked against the address it resolves to when
// it is dialed.
func Local(endpoint string) bool {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	return err == nil && u.Host != "" && private(u.Hostname())
}

// ErrNotApproved means a non-local endpoint wasn't approved by the operator.
var ErrNotApproved = i18n.Sentinel("the endpoint isn't local and the operator hasn't approved it")

// allowed reports whether the endpoint may be contacted, asking when ask is
// true and it needs approval.
func (d *Driver) allowed(ctx context.Context, ask bool) error {
	if Local(d.Endpoint) {
		return nil
	}
	if d.Approve == nil {
		return &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.Sprintf("%s: %v", d.Endpoint, ErrNotApproved)}
	}
	ok, err := d.Approve(ctx, d.Endpoint, ask)
	if err != nil {
		return &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.Sprintf("%s: %v", d.Endpoint, err)}
	}
	if !ok {
		return &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.Sprintf("%s: %v", d.Endpoint, ErrNotApproved)}
	}
	return nil
}

// noRedirect returns a redirect as the response: a 307/308 would otherwise
// send the transcript (and, on the same host, the key) somewhere else.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// metadataIPs are cloud instance metadata services (AWS, GCP, Azure, ...
// use 169.254.169.254; AWS IPv6 uses fd00:ec2::254). They are link-local or
// private but hand out credentials, so they are never treated as local:
// they need the operator's approval like any remote endpoint.
var metadataIPs = []net.IP{net.ParseIP("169.254.169.254"), net.ParseIP("fd00:ec2::254")}

func isMetadataIP(ip net.IP) bool {
	for _, m := range metadataIPs {
		if ip.Equal(m) {
			return true
		}
	}
	return false
}

// privateIP is the address rule for local endpoints.
func privateIP(ip net.IP) bool {
	return (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) && !isMetadataIP(ip)
}

// guardedDial resolves the host itself and dials only a checked address.
func guardedDial(dialer *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips, err := lookupIP(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, i18n.Errorf("%s has no address", host)
		}
		for _, ip := range ips {
			if !privateIP(ip.IP) {
				return nil, i18n.Errorf("refused: %s resolves to %s, which isn't a local or private address", host, ip.IP)
			}
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
	}
}

// clients builds the two HTTP clients once. A custom RoundTripper (tests)
// is kept as is; the default or an *http.Transport gets the dial check and
// no proxy for local endpoints.
func (d *Driver) clients() {
	d.once.Do(func() {
		base := d.HTTP
		if base == nil {
			base = http.DefaultClient
		}
		open := *base
		open.CheckRedirect = noRedirect
		d.open = &open
		guarded := open
		var t *http.Transport
		switch rt := base.Transport.(type) {
		case nil:
			t = http.DefaultTransport.(*http.Transport).Clone()
		case *http.Transport:
			t = rt.Clone()
		}
		if t != nil {
			t.Proxy = nil
			t.DialContext = guardedDial(&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second})
			t.DialTLSContext = nil
			guarded.Transport = t
		}
		d.guarded = &guarded
	})
}

// httpClient is the client for this endpoint.
func (d *Driver) httpClient() *http.Client {
	d.clients()
	if Local(d.Endpoint) {
		return d.guarded
	}
	return d.open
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
	return ip != nil && privateIP(ip)
}

func (d *Driver) key() string {
	if d.Getenv == nil {
		return ""
	}
	return strings.TrimSpace(d.Getenv("LOCAL_API_KEY"))
}

func (d *Driver) client() *httpapi.Client {
	return &httpapi.Client{HTTP: d.httpClient(), Sleep: d.Sleep, Classify: openaiwire.Classify, Secret: d.key()}
}

// Models lists the endpoint's models (GET /v1/models), sorted.
func (d *Driver) Models(ctx context.Context) ([]string, error) {
	base, err := Base(d.Endpoint)
	if err != nil {
		return nil, err
	}
	if err := d.allowed(ctx, false); err != nil {
		return nil, err
	}
	return d.models(ctx, base)
}

// models lists the models once the endpoint was allowed.
func (d *Driver) models(ctx context.Context, base string) ([]string, error) {
	hc := d.httpClient()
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
	if err := d.allowed(ctx, false); err != nil {
		st.State = provider.StateError
		st.Hint = i18n.Sprintf("%s isn't local; it is used only after you approve it on the moon's first turn", d.Endpoint)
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
	if err := d.allowed(ctx, true); err != nil {
		return nil, err
	}
	model := ""
	if req.Model == "" {
		mctx, cancel := context.WithTimeout(ctx, CheckTimeout)
		models, err := d.models(mctx, base)
		cancel()
		if err != nil || len(models) == 0 {
			return nil, &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.Sprintf("no model set and %s lists none; set `model:` in moon.yaml", d.Endpoint)}
		}
		model = models[0]
	}
	call := openaiwire.Call{Client: d.client(), URL: base + "/chat/completions", Key: d.key(), Name: "local", Model: model, NoUsage: Estimate}
	if len(req.MCP) > 0 {
		return call.StreamWithTools(ctx, req)
	}
	return call.Stream(ctx, req)
}

// PassesMCP implements provider.MCPPasser: the model gets the MCP tools
// through tool calling (basalto US-13).
func (d *Driver) PassesMCP() bool { return true }

// LimitsTools: only the allowed tools are offered to the model.
func (d *Driver) LimitsTools() bool { return true }
