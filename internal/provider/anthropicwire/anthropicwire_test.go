package anthropicwire

import (
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

func TestDecoder(t *testing.T) {
	lines := []string{
		`{"type":"message_start","message":{"id":"m1","usage":{"input_tokens":10,"cache_read_input_tokens":5,"output_tokens":1}}}`,
		`{"type":"ping"}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hmm"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"lo"}}`,
		`{"type":"brand_new_event","x":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`,
		`{"type":"message_stop"}`,
		`{"type":"message_start","message":{"id":"m2","usage":{"input_tokens":3}}}`,
		`{"type":"message_delta","usage":{"output_tokens":2}}`,
		`{"type":"message_stop"}`,
	}
	var d Decoder
	var text string
	for _, l := range lines {
		if !d.Handle([]byte(l), func(e provider.Event) { text += e.Text }) {
			t.Fatalf("not decoded: %s", l)
		}
	}
	if text != "Hello" {
		t.Errorf("text = %q", text)
	}
	u := d.Usage().Usage
	if u.In != 18 || u.Out != 9 || u.Cached != 5 || !d.Stopped || d.MessageID != "m2" {
		t.Errorf("usage = %+v stopped %v id %s", u, d.Stopped, d.MessageID)
	}
	if d.Handle([]byte("not json"), func(provider.Event) {}) {
		t.Error("garbage must not decode")
	}
}

func TestErrorCode(t *testing.T) {
	for typ, want := range map[string]provider.Code{
		"authentication_error": provider.CodeInvalidAPIKey,
		"rate_limit_error":     provider.CodeRateLimited,
		"overloaded_error":     provider.CodeUnavailable,
		"billing_error":        provider.CodeQuotaExceeded,
	} {
		if got := ErrorCode(typ, ""); got != want {
			t.Errorf("%s: %s, want %s", typ, got, want)
		}
	}
	if ErrorCode("invalid_request_error", "Your credit balance is too low") != provider.CodeQuotaExceeded {
		t.Error("credit balance must be a quota error")
	}
}
