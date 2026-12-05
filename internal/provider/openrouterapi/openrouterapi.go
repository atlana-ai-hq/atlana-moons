// Package openrouterapi reaches OpenRouter (https://openrouter.ai), one
// OpenAI-compatible API in front of many vendors' models, with an API key
// from the keychain (or OPENROUTER_API_KEY) (US-23). The key is read at call
// time, sent only as a bearer token to OpenRouter, and never logged. The
// attribution headers name moons, nothing about the user. Chat-only, like
// the other API-key drivers: no MCP tools.
package openrouterapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/httpapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/openaiwire"
)

const (
	// BaseURL is OpenRouter's API.
	BaseURL = "https://openrouter.ai/api"
	// DefaultModel lets OpenRouter pick a model when moon.yaml names none.
	DefaultModel = "openrouter/auto"
)

// Attribution is what OpenRouter shows as the calling app.
var Attribution = map[string]string{
	"HTTP-Referer": "https://atlana-ai-hq.github.io/atlana-moons/",
	"X-Title":      "moons",
}

// Driver is the openrouter-api driver.
type Driver struct {
	Keys    *auth.Keys
	HTTP    *http.Client
	BaseURL string        // "" uses BaseURL; tests point it at httptest
	Sleep   httpapi.Sleep // retry wait; nil sleeps for real
}

var _ provider.KeyDriver = (*Driver)(nil)

func (d *Driver) ID() string          { return "openrouter-api" }
func (d *Driver) Provider() string    { return "openrouter" }
func (d *Driver) Mode() provider.Mode { return provider.ModeAPIKey }
func (d *Driver) Account() string     { return "openrouter" }

func (d *Driver) base() string {
	if d.BaseURL == "" {
		return BaseURL
	}
	return strings.TrimRight(d.BaseURL, "/")
}

// Check implements provider.Driver: it only looks for a key, offline.
func (d *Driver) Check(context.Context) (provider.Status, error) {
	return httpapi.CheckKey(d, d.Keys), nil
}

func (d *Driver) client(key string) *httpapi.Client {
	return &httpapi.Client{HTTP: d.HTTP, Sleep: d.Sleep, Classify: Classify, Secret: key}
}

// Validate implements provider.KeyDriver with GET /v1/key, which reports the
// key's limits and spends no tokens.
func (d *Driver) Validate(ctx context.Context, key string) error {
	resp, err := d.client(key).Do(ctx, func(ctx context.Context) (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, d.base()+"/v1/key", nil)
		if err == nil {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		return r, err
	})
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// Classify reads OpenRouter's errors: the OpenAI body shape, plus 402 for a
// key or account without credits.
func Classify(status int, body []byte) *provider.Error {
	e := openaiwire.Classify(status, body)
	if status == http.StatusPaymentRequired {
		e.Code = provider.CodeQuotaExceeded
	}
	return e
}

// Stream implements provider.Driver over SSE.
func (d *Driver) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	if len(req.Messages) == 0 {
		return nil, &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.T("no messages to send")}
	}
	key, err := httpapi.Key(d, d.Keys)
	if err != nil {
		return nil, err
	}
	return openaiwire.Call{Client: d.client(key), URL: d.base() + "/v1/chat/completions", Key: key,
		Name: "openrouter", Model: DefaultModel, Headers: Attribution}.Stream(ctx, req)
}
