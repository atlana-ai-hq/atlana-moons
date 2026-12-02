// Package anthropicwire decodes the Anthropic Messages API streaming events
// (message_start, content_block_delta, message_delta, message_stop, error).
// The anthropic-api driver reads them from SSE; the grok CLI prints the same
// events as NDJSON with `--output-format streaming-messages-json`.
package anthropicwire

import (
	"encoding/json"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

type usage struct {
	Input         int `json:"input_tokens"`
	CacheCreation int `json:"cache_creation_input_tokens"`
	CacheRead     int `json:"cache_read_input_tokens"`
	Output        int `json:"output_tokens"`
}

type event struct {
	Type    string `json:"type"`
	Message *struct {
		ID    string `json:"id"`
		Usage *usage `json:"usage"`
	} `json:"message"`
	Delta *struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"delta"`
	Usage *usage `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// Decoder turns events into provider events and adds up usage across the
// messages of one reply (an agent CLI may send several).
type Decoder struct {
	In, Out, Cached  int
	MessageID        string
	Stopped          bool // at least one message_stop arrived
	curOut           int
	curIn, curCached int // input totals of the current message
}

// Known reports whether raw is a JSON object with a "type" field.
func Known(raw []byte) bool {
	var e struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(raw, &e) == nil && e.Type != ""
}

// Handle decodes one event. It returns false when raw isn't a JSON event.
// Unknown event types are ignored, as the API asks clients to do.
func (d *Decoder) Handle(raw []byte, send func(provider.Event)) bool {
	var e event
	if err := json.Unmarshal(raw, &e); err != nil || e.Type == "" {
		return false
	}
	switch e.Type {
	case "message_start":
		d.curOut, d.curIn, d.curCached = 0, 0, 0
		if e.Message != nil {
			if e.Message.ID != "" {
				d.MessageID = e.Message.ID
			}
			if u := e.Message.Usage; u != nil {
				d.curIn = u.Input + u.CacheCreation + u.CacheRead
				d.curCached = u.CacheRead
				d.In += d.curIn
				d.Cached += d.curCached
				d.curOut = u.Output
			}
		}
	case "content_block_delta":
		if e.Delta != nil && e.Delta.Type == "text_delta" && e.Delta.Text != "" {
			send(provider.Event{Kind: provider.EventTextDelta, Text: e.Delta.Text})
		}
	case "message_delta":
		if e.Usage != nil && e.Usage.Output > 0 {
			d.curOut = e.Usage.Output // cumulative for this message
		}
		// Input totals here are cumulative too; some servers (grok) send
		// them only here, with zeros in message_start. Count the growth.
		if u := e.Usage; u != nil {
			if in := u.Input + u.CacheCreation + u.CacheRead; in > d.curIn {
				d.In += in - d.curIn
				d.curIn = in
			}
			if u.CacheRead > d.curCached {
				d.Cached += u.CacheRead - d.curCached
				d.curCached = u.CacheRead
			}
		}
	case "message_stop":
		d.Out += d.curOut
		d.curOut = 0
		d.Stopped = true
	case "error":
		msg, typ := "", ""
		if e.Error != nil {
			msg, typ = e.Error.Message, e.Error.Type
		}
		send(provider.Event{Kind: provider.EventError, Err: &provider.Error{Code: ErrorCode(typ, msg), Message: msg}})
	}
	return true
}

// Usage returns the usage event for what was decoded so far.
func (d *Decoder) Usage() provider.Event {
	return provider.Event{Kind: provider.EventUsage, Usage: &provider.Usage{In: d.In, Out: d.Out + d.curOut, Cached: d.Cached}}
}

// ErrorCode maps an Anthropic error type to the error taxonomy.
func ErrorCode(typ, msg string) provider.Code {
	switch typ {
	case "authentication_error", "permission_error":
		return provider.CodeInvalidAPIKey
	case "rate_limit_error":
		return provider.CodeRateLimited
	case "billing_error":
		return provider.CodeQuotaExceeded
	case "invalid_request_error":
		if strings.Contains(strings.ToLower(msg), "credit balance") {
			return provider.CodeQuotaExceeded
		}
		return provider.CodeUnavailable
	default:
		return provider.CodeUnavailable
	}
}
