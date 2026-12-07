// Package openaiwire is the OpenAI-compatible chat completions wire format
// (US-15): the request body, the SSE stream of deltas and the usage, and the
// error bodies. xAI, OpenAI and local servers (Ollama, LM Studio, llama.cpp,
// vLLM) all speak it.
package openaiwire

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

// Classify reads an error body, either {"error":"message"} or the OpenAI
// shape {"error":{"message","type"}}.
func Classify(status int, body []byte) *provider.Error {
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
	// Some servers answer a wrong key with 400 "Incorrect API key provided".
	if status == http.StatusBadRequest && strings.Contains(strings.ToLower(msg), "api key") {
		code = provider.CodeInvalidAPIKey
	}
	// A key with no credits comes back as 403 or 429; neither is retried.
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
	} `json:"choices"`
	Usage *struct {
		Prompt     int     `json:"prompt_tokens"`
		Completion int     `json:"completion_tokens"`
		Cost       float64 `json:"cost"` // OpenRouter reports the call's cost in USD
		Details    struct {
			Cached int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Call is one streamed chat completion.
type Call struct {
	Client *httpapi.Client // retries, error classification, key scrubbing
	URL    string          // the full .../chat/completions URL
	Key    string          // sent as a bearer token; "" sends none
	Name   string          // the API's name for messages, e.g. "xai"
	Model  string          // used when the request names none
	// Headers are extra request headers (OpenRouter's app attribution).
	Headers map[string]string
	// NoUsage is called when the stream ended without usage (some local
	// servers); it returns the usage to report. nil reports zeros.
	NoUsage func(req provider.Request, reply string) provider.Usage
}

// Stream sends req and returns its events: text deltas, then usage and done,
// or one error.
func (c Call) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	if len(req.Messages) == 0 {
		return nil, &provider.Error{Code: provider.CodeSpecInvalid, Message: i18n.T("no messages to send")}
	}
	b := body{Model: req.Model, MaxTokens: req.MaxOutput, Stream: true}
	if b.Model == "" {
		b.Model = c.Model
	}
	b.StreamOptions.IncludeUsage = true
	if req.System != "" {
		b.Messages = append(b.Messages, message{Role: "system", Content: req.System})
	}
	for _, m := range req.Messages {
		b.Messages = append(b.Messages, message{Role: m.Role, Content: m.Text})
	}
	payload, _ := json.Marshal(b)
	key := c.Key
	resp, err := c.Client.Do(ctx, func(ctx context.Context) (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(payload))
		if err == nil {
			if key != "" {
				r.Header.Set("Authorization", "Bearer "+key)
			}
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "text/event-stream")
			for k, v := range c.Headers {
				r.Header.Set(k, v)
			}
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
		var usage *provider.Usage
		var reply strings.Builder
		done, failed := false, false
		serr := httpapi.SSE(resp.Body, func(_, data string) bool {
			if strings.TrimSpace(data) == "[DONE]" {
				done = true
				return false
			}
			var ch chunk
			if err := json.Unmarshal([]byte(data), &ch); err != nil {
				send(httpapi.ErrEvent(&provider.Error{Code: provider.CodeStreamParse, Message: i18n.Sprintf("unexpected output from %s: %.120s", c.Name, data)}))
				return true
			}
			if ch.Error != nil {
				failed = true
				send(httpapi.ErrEvent(&provider.Error{Code: provider.CodeUnavailable, Message: auth.Redact(ch.Error.Message)}))
				return false
			}
			for _, x := range ch.Choices {
				if x.Delta.Content != "" {
					reply.WriteString(x.Delta.Content)
					send(provider.Event{Kind: provider.EventTextDelta, Text: x.Delta.Content})
				}
			}
			if u := ch.Usage; u != nil {
				// prompt_tokens includes cached_tokens; In is only the new input.
				usage = &provider.Usage{In: u.Prompt - u.Details.Cached, Out: u.Completion, Cached: u.Details.Cached, CostUSD: u.Cost}
			}
			return true
		})
		switch {
		case ctx.Err() != nil, failed:
		case done:
			u := provider.Usage{}
			switch {
			case usage != nil:
				u = *usage
			case c.NoUsage != nil:
				u = c.NoUsage(req, reply.String())
			}
			send(provider.Event{Kind: provider.EventUsage, Usage: &u})
			send(provider.Event{Kind: provider.EventDone})
		default:
			send(httpapi.ErrEvent(httpapi.Broken(c.Name, serr)))
		}
	}()
	return out, nil
}
