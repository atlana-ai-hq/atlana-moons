package anthropicapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

const testKey = "sk-ant-api03-TESTKEY-0123456789"

type memKeyring map[string]string

func (m memKeyring) Get(s, a string) (string, error) {
	if v, ok := m[s+"/"+a]; ok {
		return v, nil
	}
	return "", auth.ErrNotFound
}
func (m memKeyring) Set(s, a, v string) error { m[s+"/"+a] = v; return nil }
func (m memKeyring) Delete(s, a string) error { delete(m, s+"/"+a); return nil }

type sleeps struct {
	mu sync.Mutex
	d  []time.Duration
}

func (s *sleeps) sleep(_ context.Context, d time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d = append(s.d, d)
	return nil
}

func newDriver(t *testing.T, h http.HandlerFunc) (*Driver, *sleeps) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	sl := &sleeps{}
	return &Driver{
		Keys:    &auth.Keys{Backend: memKeyring{"atlana-moons/anthropic": testKey}},
		HTTP:    srv.Client(),
		BaseURL: srv.URL,
		Sleep:   sl.sleep,
	}, sl
}

func authError(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	// A provider that echoes the key must not leak it through our errors.
	fmt.Fprintf(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key %s"}}`, r.Header.Get("x-api-key"))
}

func TestValidate(t *testing.T) {
	var got *http.Request
	d, _ := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		if r.Header.Get("x-api-key") != "sk-ant-good-1234" {
			authError(w, r)
			return
		}
		fmt.Fprint(w, `{"data":[]}`)
	})
	if err := d.Validate(context.Background(), "sk-ant-good-1234"); err != nil {
		t.Fatal(err)
	}
	if got.Method != http.MethodGet || got.URL.Path != "/v1/models" || got.Header.Get("anthropic-version") != APIVersion {
		t.Errorf("request %s %s %v", got.Method, got.URL, got.Header)
	}
	err := d.Validate(context.Background(), testKey)
	var pe *provider.Error
	if !errors.As(err, &pe) || pe.Code != provider.CodeInvalidAPIKey || !strings.Contains(pe.Message, "invalid x-api-key") {
		t.Fatalf("err %v", err)
	}
	if strings.Contains(err.Error(), "TESTKEY") {
		t.Errorf("error leaks the key: %v", err)
	}
}

const sse = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"usage\":{\"input_tokens\":12,\"cache_read_input_tokens\":3,\"output_tokens\":1}}}\n\n" +
	"event: ping\ndata: {\"type\":\"ping\"}\n\n" +
	"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi \"}}\n\n" +
	"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"there\"}}\n\n" +
	"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":4}}\n\n" +
	"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"

type result struct {
	text   string
	usage  *provider.Usage
	done   bool
	errors []*provider.Error
}

func collect(ch <-chan provider.Event) result {
	var r result
	for e := range ch {
		switch e.Kind {
		case provider.EventTextDelta:
			r.text += e.Text
		case provider.EventUsage:
			r.usage = e.Usage
		case provider.EventDone:
			r.done = true
		case provider.EventError:
			r.errors = append(r.errors, e.Err)
		}
	}
	return r
}

var req = provider.Request{Model: "claude-opus-4-1", System: "You are moon-a.", MaxOutput: 100,
	Messages: []provider.Message{{Role: "user", Text: "hi"}, {Role: "assistant", Text: "hello"}, {Role: "user", Text: "again"}},
	MCP:      []provider.MCPServer{{Name: "fs", Command: "x"}}}

func TestStream(t *testing.T) {
	var body map[string]any
	d, _ := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != testKey {
			t.Errorf("request %s %v", r.URL, r.Header)
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("content-type", "text/event-stream")
		fmt.Fprint(w, sse)
	})
	ch, err := d.Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	r := collect(ch)
	if r.text != "Hi there" || !r.done || len(r.errors) > 0 {
		t.Fatalf("%+v", r)
	}
	if u := r.usage; u.In != 15 || u.Out != 4 || u.Cached != 3 {
		t.Errorf("usage %+v", u)
	}
	if body["model"] != "claude-opus-4-1" || body["system"] != "You are moon-a." || body["stream"] != true || body["max_tokens"] != float64(100) {
		t.Errorf("body %v", body)
	}
	if len(body["messages"].([]any)) != 3 {
		t.Errorf("messages %v", body["messages"])
	}
	if _, ok := body["tools"]; ok {
		t.Error("API-key moons are chat-only: no tools")
	}
}

func TestRetries(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		code   provider.Code
	}{
		{"429", http.StatusTooManyRequests, provider.CodeRateLimited},
		{"500", http.StatusInternalServerError, provider.CodeUnavailable},
		{"529", 529, provider.CodeUnavailable},
	} {
		t.Run(c.name+" then ok", func(t *testing.T) {
			calls := 0
			d, sl := newDriver(t, func(w http.ResponseWriter, _ *http.Request) {
				calls++
				if calls <= 2 {
					w.WriteHeader(c.status)
					fmt.Fprint(w, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`)
					return
				}
				fmt.Fprint(w, sse)
			})
			ch, err := d.Stream(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if r := collect(ch); !r.done {
				t.Fatalf("%+v", r)
			}
			if fmt.Sprint(sl.d) != "[2s 4s]" {
				t.Errorf("backoff %v", sl.d)
			}
		})
		t.Run(c.name+" always", func(t *testing.T) {
			calls := 0
			d, sl := newDriver(t, func(w http.ResponseWriter, _ *http.Request) {
				calls++
				w.WriteHeader(c.status)
				fmt.Fprint(w, `{"type":"error","error":{"type":"x","message":"try later"}}`)
			})
			_, err := d.Stream(context.Background(), req)
			var pe *provider.Error
			if !errors.As(err, &pe) || pe.Code != c.code || pe.Message != "try later" {
				t.Fatalf("err %v", err)
			}
			if calls != 4 || fmt.Sprint(sl.d) != "[2s 4s 8s]" {
				t.Errorf("calls %d backoff %v", calls, sl.d)
			}
		})
	}
}

func TestNoRetry(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"401": authError,
		"quota": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low"}}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			d, sl := newDriver(t, h)
			_, err := d.Stream(context.Background(), req)
			if err == nil || len(sl.d) != 0 {
				t.Fatalf("err %v sleeps %v", err, sl.d)
			}
			if strings.Contains(err.Error(), "TESTKEY") {
				t.Errorf("leak: %v", err)
			}
		})
	}
}

func TestBrokenStream(t *testing.T) {
	d, _ := newDriver(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		fmt.Fprint(w, strings.SplitAfter(sse, "\n\n")[0]+"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi\"}}\n\n")
		w.(http.Flusher).Flush()
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	})
	ch, err := d.Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	r := collect(ch)
	if r.text != "Hi" || r.done || len(r.errors) != 1 || r.errors[0].Code != provider.CodeUnavailable {
		t.Fatalf("%+v", r)
	}
}

func TestStreamErrorEvent(t *testing.T) {
	d, _ := newDriver(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n")
	})
	ch, _ := d.Stream(context.Background(), req)
	r := collect(ch)
	if r.done || len(r.errors) != 1 || r.errors[0].Message != "Overloaded" {
		t.Fatalf("%+v", r)
	}
}

func TestKeySources(t *testing.T) {
	d, _ := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "sk-ant-env-9999" {
			authError(w, r)
			return
		}
		fmt.Fprint(w, sse)
	})
	d.Keys = &auth.Keys{Backend: memKeyring{}, Getenv: func(k string) string {
		if k == "ANTHROPIC_API_KEY" {
			return "sk-ant-env-9999"
		}
		return ""
	}}
	if st, _ := d.Check(context.Background()); st.State != provider.StateConnected || st.Plan != "env" || st.Mode != provider.ModeAPIKey {
		t.Errorf("status %+v", st)
	}
	ch, err := d.Stream(context.Background(), req)
	if err != nil || !collect(ch).done {
		t.Fatalf("env key: %v", err)
	}
	d.Keys = &auth.Keys{Backend: memKeyring{}}
	if st, _ := d.Check(context.Background()); st.State != provider.StateNotLoggedIn || !strings.Contains(st.Hint, "moons login --api-key anthropic") {
		t.Errorf("status %+v", st)
	}
	if _, err := d.Stream(context.Background(), req); err == nil {
		t.Error("no key must fail")
	}
	d.Keys = nil
	if st, _ := d.Check(context.Background()); st.State != provider.StateError || !strings.Contains(st.Hint, "keychain") {
		t.Errorf("no keychain: %+v", st)
	}
}
