// Package openaiapi reaches OpenAI through its chat completions API with an
// API key from the keychain (or OPENAI_API_KEY) (US-15). The key is read at
// call time, sent only as a bearer token to the official endpoint, and never
// logged. Chat-only, like the other API-key drivers: no MCP tools.
package openaiapi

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
	// BaseURL is the official endpoint.
	BaseURL = "https://api.openai.com"
	// DefaultModel is used when moon.yaml names none (assumption: kept in step
	// with OpenAI's current model list).
	DefaultModel = "gpt-4.1"
)

// Driver is the openai-api driver.
type Driver struct {
	Keys    *auth.Keys
	HTTP    *http.Client
	BaseURL string        // "" uses BaseURL; tests point it at httptest
	Sleep   httpapi.Sleep // retry wait; nil sleeps for real
}

var _ provider.KeyDriver = (*Driver)(nil)

// ID implements provider.Driver.
func (d *Driver) ID() string { return "openai-api" }

// Provider implements provider.Driver.
func (d *Driver) Provider() string { return "openai" }

// Mode implements provider.KeyDriver.
func (d *Driver) Mode() provider.Mode { return provider.ModeAPIKey }

// Account implements provider.KeyDriver.
func (d *Driver) Account() string { return "openai" }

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
	return &httpapi.Client{HTTP: d.HTTP, Sleep: d.Sleep, Classify: classify, Secret: key}
}

// Validate implements provider.KeyDriver with GET /v1/models, which spends no tokens.
func (d *Driver) Validate(ctx context.Context, key string) error {
	resp, err := d.client(key).Do(ctx, func(ctx context.Context) (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, d.base()+"/v1/models", nil)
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

// classify reads OpenAI's error body.
func classify(status int, body []byte) *provider.Error { return openaiwire.Classify(status, body) }

// Stream implements provider.Driver over SSE.
func (d *Driver) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	if len(req.Messages) == 0 {
		return nil, &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.T("no messages to send")}
	}
	key, err := httpapi.Key(d, d.Keys)
	if err != nil {
		return nil, err
	}
	return openaiwire.Call{Client: d.client(key), URL: d.base() + "/v1/chat/completions", Key: key, Name: "openai", Model: DefaultModel}.Stream(ctx, req)
}
