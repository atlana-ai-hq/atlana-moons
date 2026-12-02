// Package xaiapi reaches Grok through the xAI API (OpenAI-compatible chat
// completions) with an API key from the keychain (or XAI_API_KEY). The key is
// read at call time, sent only as a bearer token to the official endpoint, and
// never logged. Chat-only in the MVP: no MCP tools.
package xaiapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/httpapi"
)

const (
	// BaseURL is the official endpoint.
	BaseURL = "https://api.x.ai"
	// DefaultModel is used when moon.yaml names none (assumption: kept in step
	// with xAI's current model list).
	DefaultModel = "grok-4"
)

// Driver is the xai-api driver.
type Driver struct {
	Keys    *auth.Keys
	HTTP    *http.Client
	BaseURL string        // "" uses BaseURL; tests point it at httptest
	Sleep   httpapi.Sleep // retry wait; nil sleeps for real
}

var _ provider.KeyDriver = (*Driver)(nil)

// ID implements provider.Driver.
func (d *Driver) ID() string { return "xai-api" }

// Provider implements provider.Driver.
func (d *Driver) Provider() string { return "grok" }

// Mode implements provider.KeyDriver.
func (d *Driver) Mode() provider.Mode { return provider.ModeAPIKey }

// Account implements provider.KeyDriver.
func (d *Driver) Account() string { return "xai" }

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

// classify reads xAI's error body, either {"code","error":"message"} or the
// OpenAI shape {"error":{"message","type"}}.
func classify(status int, body []byte) *provider.Error {
	msg := strings.TrimSpace(string(body))
	var flat struct {
		Error string `json:"error"`
	}
	var nested struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	switch {
	case json.Unmarshal(body, &flat) == nil && flat.Error != "":
		msg = flat.Error
	case json.Unmarshal(body, &nested) == nil && nested.Error.Message != "":
		msg = nested.Error.Message
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	code := httpapi.CodeFor(status)
	// xAI answers a wrong key with 400 "Incorrect API key provided".
	if status == http.StatusBadRequest && strings.Contains(strings.ToLower(msg), "api key") {
		code = provider.CodeInvalidAPIKey
	}
	// xAI answers a key with no credits with 403 or 429; neither is retried.
	if (status == http.StatusTooManyRequests || status == http.StatusForbidden) && httpapi.IsQuota(msg) {
		code = provider.CodeQuotaExceeded
	}
	return &provider.Error{Code: code, Message: msg}
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type body struct {
	Model         string    `json:"model"`
	Messages      []message `json:"messages"`
	MaxTokens     int       `json:"max_tokens,omitempty"`
	Stream        bool      `json:"stream"`
	StreamOptions struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options"`
}

type chunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		Prompt     int `json:"prompt_tokens"`
		Completion int `json:"completion_tokens"`
		Details    struct {
			Cached int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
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
	b := body{Model: req.Model, MaxTokens: req.MaxOutput, Stream: true}
	if b.Model == "" {
		b.Model = DefaultModel
	}
	b.StreamOptions.IncludeUsage = true
	if req.System != "" {
		b.Messages = append(b.Messages, message{Role: "system", Content: req.System})
	}
	for _, m := range req.Messages {
		b.Messages = append(b.Messages, message{Role: m.Role, Content: m.Text})
	}
	payload, _ := json.Marshal(b)
	resp, err := d.client(key).Do(ctx, func(ctx context.Context) (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, d.base()+"/v1/chat/completions", bytes.NewReader(payload))
		if err == nil {
			r.Header.Set("Authorization", "Bearer "+key)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "text/event-stream")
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
		var usage provider.Usage
		done, failed := false, false
		serr := httpapi.SSE(resp.Body, func(_, data string) bool {
			if strings.TrimSpace(data) == "[DONE]" {
				done = true
				return false
			}
			var c chunk
			if err := json.Unmarshal([]byte(data), &c); err != nil {
				send(httpapi.ErrEvent(&provider.Error{Code: provider.CodeStreamParse, Message: i18n.Sprintf("unexpected output from %s: %.120s", "xai", data)}))
				return true
			}
			if c.Error != nil {
				failed = true
				send(httpapi.ErrEvent(&provider.Error{Code: provider.CodeUnavailable, Message: auth.Redact(c.Error.Message)}))
				return false
			}
			for _, ch := range c.Choices {
				if ch.Delta.Content != "" {
					send(provider.Event{Kind: provider.EventTextDelta, Text: ch.Delta.Content})
				}
			}
			if u := c.Usage; u != nil {
				usage = provider.Usage{In: u.Prompt, Out: u.Completion, Cached: u.Details.Cached}
			}
			return true
		})
		switch {
		case ctx.Err() != nil, failed:
		case done:
			u := usage
			send(provider.Event{Kind: provider.EventUsage, Usage: &u})
			send(provider.Event{Kind: provider.EventDone})
		default:
			send(httpapi.ErrEvent(httpapi.Broken("xai", serr)))
		}
	}()
	return out, nil
}
