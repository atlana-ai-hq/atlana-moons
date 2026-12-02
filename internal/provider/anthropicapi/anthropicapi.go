// Package anthropicapi reaches Claude through the Anthropic Messages API with
// an API key from the keychain (or ANTHROPIC_API_KEY). The key is read at call
// time, sent only in the x-api-key header to the official endpoint, and never
// logged. Chat-only in the MVP: no MCP tools.
package anthropicapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/anthropicwire"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/httpapi"
)

const (
	// BaseURL is the official endpoint.
	BaseURL = "https://api.anthropic.com"
	// APIVersion is the anthropic-version header.
	APIVersion = "2023-06-01"
	// DefaultModel is used when moon.yaml names none (assumption: kept in step
	// with Anthropic's current model list).
	DefaultModel = "claude-sonnet-5-5"
	// DefaultMaxOutput is max_tokens when the request sets none.
	DefaultMaxOutput = 8192
)

// Driver is the anthropic-api driver.
type Driver struct {
	Keys    *auth.Keys
	HTTP    *http.Client
	BaseURL string        // "" uses BaseURL; tests point it at httptest
	Sleep   httpapi.Sleep // retry wait; nil sleeps for real
}

var _ provider.KeyDriver = (*Driver)(nil)

// ID implements provider.Driver.
func (d *Driver) ID() string { return "anthropic-api" }

// Provider implements provider.Driver.
func (d *Driver) Provider() string { return "claude" }

// Mode implements provider.KeyDriver.
func (d *Driver) Mode() provider.Mode { return provider.ModeAPIKey }

// Account implements provider.KeyDriver.
func (d *Driver) Account() string { return "anthropic" }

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

func (d *Driver) headers(r *http.Request, key string) {
	r.Header.Set("x-api-key", key)
	r.Header.Set("anthropic-version", APIVersion)
	r.Header.Set("content-type", "application/json")
}

// Validate implements provider.KeyDriver with GET /v1/models, which spends no tokens.
func (d *Driver) Validate(ctx context.Context, key string) error {
	resp, err := d.client(key).Do(ctx, func(ctx context.Context) (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, d.base()+"/v1/models?limit=1", nil)
		if err == nil {
			d.headers(r, key)
		}
		return r, err
	})
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// classify reads Anthropic's error body: {"type":"error","error":{"type","message"}}.
func classify(status int, body []byte) *provider.Error {
	var b struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := strings.TrimSpace(string(body))
	if json.Unmarshal(body, &b) == nil && b.Error.Message != "" {
		msg = b.Error.Message
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	code := httpapi.CodeFor(status)
	switch {
	case b.Error.Type == "billing_error", status == http.StatusTooManyRequests && httpapi.IsQuota(msg):
		code = provider.CodeQuotaExceeded
	case status == http.StatusBadRequest && b.Error.Type != "":
		code = anthropicwire.ErrorCode(b.Error.Type, msg)
	}
	return &provider.Error{Code: code, Message: msg}
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type body struct {
	Model     string    `json:"model"`
	MaxTokens int       `json:"max_tokens"`
	System    string    `json:"system,omitempty"`
	Messages  []message `json:"messages"`
	Stream    bool      `json:"stream"`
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
	b := body{Model: req.Model, MaxTokens: req.MaxOutput, System: req.System, Stream: true}
	if b.Model == "" {
		b.Model = DefaultModel
	}
	if b.MaxTokens <= 0 {
		b.MaxTokens = DefaultMaxOutput
	}
	for _, m := range req.Messages {
		b.Messages = append(b.Messages, message{Role: m.Role, Content: m.Text})
	}
	payload, _ := json.Marshal(b)
	resp, err := d.client(key).Do(ctx, func(ctx context.Context) (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, d.base()+"/v1/messages", bytes.NewReader(payload))
		if err == nil {
			d.headers(r, key)
			r.Header.Set("accept", "text/event-stream")
		}
		return r, err
	})
	key = ""
	if err != nil {
		return nil, err
	}
	out := make(chan provider.Event, 64)
	go func() {
		defer close(out)
		defer resp.Body.Close()
		send := func(e provider.Event) {
			select {
			case out <- e:
			case <-ctx.Done():
			}
		}
		var dec anthropicwire.Decoder
		failed := false
		serr := httpapi.SSE(resp.Body, func(_, data string) bool {
			if !dec.Handle([]byte(data), func(e provider.Event) {
				if e.Kind == provider.EventError {
					failed = true
				}
				send(e)
			}) {
				send(httpapi.ErrEvent(&provider.Error{Code: provider.CodeStreamParse, Message: i18n.Sprintf("unexpected output from %s: %.120s", "anthropic", data)}))
			}
			return !failed && !dec.Stopped
		})
		switch {
		case ctx.Err() != nil, failed:
		case dec.Stopped:
			send(dec.Usage())
			send(provider.Event{Kind: provider.EventDone})
		default:
			send(httpapi.ErrEvent(httpapi.Broken("anthropic", serr)))
		}
	}()
	return out, nil
}
