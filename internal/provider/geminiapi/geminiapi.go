// Package geminiapi reaches Gemini through the Generative Language API
// (streamGenerateContent over SSE) with an API key from the keychain (or
// GEMINI_API_KEY) (US-15). The key goes only in the x-goog-api-key header,
// never in the URL, and is never logged. Chat-only, like the other API-key
// drivers: no MCP tools.
package geminiapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/httpapi"
)

const (
	// BaseURL is the official endpoint.
	BaseURL = "https://generativelanguage.googleapis.com"
	// DefaultModel is used when moon.yaml names none (assumption: kept in step
	// with Google's current model list).
	DefaultModel = "gemini-2.5-flash"
)

// Driver is the gemini-api driver.
type Driver struct {
	Keys    *auth.Keys
	HTTP    *http.Client
	BaseURL string        // "" uses BaseURL; tests point it at httptest
	Sleep   httpapi.Sleep // retry wait; nil sleeps for real
}

var _ provider.KeyDriver = (*Driver)(nil)

// ID implements provider.Driver.
func (d *Driver) ID() string { return "gemini-api" }

// Provider implements provider.Driver.
func (d *Driver) Provider() string { return "gemini" }

// Mode implements provider.KeyDriver.
func (d *Driver) Mode() provider.Mode { return provider.ModeAPIKey }

// Account implements provider.KeyDriver.
func (d *Driver) Account() string { return "gemini" }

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

// Validate implements provider.KeyDriver with GET /v1beta/models, which
// spends no tokens.
func (d *Driver) Validate(ctx context.Context, key string) error {
	resp, err := d.client(key).Do(ctx, func(ctx context.Context) (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, d.base()+"/v1beta/models", nil)
		if err == nil {
			r.Header.Set("x-goog-api-key", key)
		}
		return r, err
	})
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// classify reads Google's error body {"error":{"code","message","status"}}.
func classify(status int, body []byte) *provider.Error {
	var e struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	msg := strings.TrimSpace(string(body))
	if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
		msg = e.Error.Message
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	code := httpapi.CodeFor(status)
	low := strings.ToLower(msg)
	// Google answers a wrong key with 400 "API key not valid".
	if status == http.StatusBadRequest && strings.Contains(low, "api key") {
		code = provider.CodeInvalidAPIKey
	}
	if status == http.StatusTooManyRequests && (e.Error.Status == "RESOURCE_EXHAUSTED" && strings.Contains(low, "quota") || httpapi.IsQuota(msg)) {
		code = provider.CodeQuotaExceeded
	}
	return &provider.Error{Code: code, Message: msg}
}

type part struct {
	Text string `json:"text"`
}

type content struct {
	Role  string `json:"role,omitempty"`
	Parts []part `json:"parts"`
}

type body struct {
	Contents          []content `json:"contents"`
	SystemInstruction *content  `json:"systemInstruction,omitempty"`
	GenerationConfig  struct {
		MaxOutputTokens int `json:"maxOutputTokens,omitempty"`
	} `json:"generationConfig"`
}

type chunk struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text    string `json:"text"`
				Thought bool   `json:"thought"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback *struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	UsageMetadata *struct {
		Prompt     int `json:"promptTokenCount"`
		Candidates int `json:"candidatesTokenCount"`
		Thoughts   int `json:"thoughtsTokenCount"`
		Cached     int `json:"cachedContentTokenCount"`
	} `json:"usageMetadata"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// blocked finish reasons end the turn with an error.
var blocked = map[string]bool{"SAFETY": true, "RECITATION": true, "BLOCKLIST": true, "PROHIBITED_CONTENT": true, "SPII": true}

// Stream implements provider.Driver over SSE.
func (d *Driver) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	if len(req.Messages) == 0 {
		return nil, &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.T("no messages to send")}
	}
	key, err := httpapi.Key(d, d.Keys)
	if err != nil {
		return nil, err
	}
	model := req.Model
	if model == "" {
		model = DefaultModel
	}
	var b body
	b.GenerationConfig.MaxOutputTokens = req.MaxOutput
	if req.System != "" {
		b.SystemInstruction = &content{Parts: []part{{Text: req.System}}}
	}
	for _, m := range req.Messages {
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		b.Contents = append(b.Contents, content{Role: role, Parts: []part{{Text: m.Text}}})
	}
	payload, _ := json.Marshal(b)
	u := d.base() + "/v1beta/models/" + url.PathEscape(model) + ":streamGenerateContent?alt=sse"
	resp, err := d.client(key).Do(ctx, func(ctx context.Context) (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
		if err == nil {
			r.Header.Set("x-goog-api-key", key)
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
		finished, failed := false, false
		fail := func(msg string) {
			failed = true
			send(httpapi.ErrEvent(&provider.Error{Code: provider.CodeUnavailable, Message: auth.Redact(msg)}))
		}
		serr := httpapi.SSE(resp.Body, func(_, data string) bool {
			var c chunk
			if err := json.Unmarshal([]byte(data), &c); err != nil {
				send(httpapi.ErrEvent(&provider.Error{Code: provider.CodeStreamParse, Message: i18n.Sprintf("unexpected output from %s: %.120s", "gemini", data)}))
				return true
			}
			if c.Error != nil {
				fail(c.Error.Message)
				return false
			}
			if c.PromptFeedback != nil && c.PromptFeedback.BlockReason != "" {
				fail(i18n.Sprintf("Gemini blocked the prompt (%s)", c.PromptFeedback.BlockReason))
				return false
			}
			if u := c.UsageMetadata; u != nil {
				// promptTokenCount includes cachedContentTokenCount; In is only the new input.
				usage = provider.Usage{In: u.Prompt - u.Cached, Out: u.Candidates + u.Thoughts, Cached: u.Cached}
			}
			for _, cand := range c.Candidates {
				for _, p := range cand.Content.Parts {
					if p.Text != "" && !p.Thought {
						send(provider.Event{Kind: provider.EventTextDelta, Text: p.Text})
					}
				}
				if r := cand.FinishReason; r != "" {
					if blocked[r] {
						fail(i18n.Sprintf("Gemini stopped the reply (%s)", r))
						return false
					}
					finished = true
				}
			}
			return true
		})
		switch {
		case ctx.Err() != nil, failed:
		case finished && serr == nil:
			u := usage
			send(provider.Event{Kind: provider.EventUsage, Usage: &u})
			send(provider.Event{Kind: provider.EventDone})
		default:
			send(httpapi.ErrEvent(httpapi.Broken("gemini", serr)))
		}
	}()
	return out, nil
}
