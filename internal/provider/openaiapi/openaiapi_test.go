package openaiapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

const testKey = "sk-TESTKEY0123456789abcdef"

type memKeyring map[string]string

func (m memKeyring) Get(s, a string) (string, error) {
	if v, ok := m[s+"/"+a]; ok {
		return v, nil
	}
	return "", auth.ErrNotFound
}
func (m memKeyring) Set(s, a, v string) error { m[s+"/"+a] = v; return nil }
func (m memKeyring) Delete(s, a string) error { delete(m, s+"/"+a); return nil }

func newDriver(t *testing.T, h http.HandlerFunc) (*Driver, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	var sl []time.Duration
	return &Driver{
		Keys:    &auth.Keys{Backend: memKeyring{"atlana-moons/openai": testKey}},
		HTTP:    srv.Client(),
		BaseURL: srv.URL,
		Sleep:   func(_ context.Context, d time.Duration) error { sl = append(sl, d); return nil },
	}, &sl
}

// badKey answers like OpenAI does for a wrong key (401), echoing part of it.
func badKey(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusUnauthorized)
	fmt.Fprintf(w, `{"error":{"message":"Incorrect API key provided: %s. You can find your API key at https://platform.openai.com/account/api-keys.","type":"invalid_request_error","code":"invalid_api_key"}}`,
		strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
}

func TestValidate(t *testing.T) {
	d, _ := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Method != http.MethodGet {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		if r.Header.Get("Authorization") != "Bearer sk-good-1234" {
			badKey(w, r)
			return
		}
		fmt.Fprint(w, `{"data":[]}`)
	})
	if err := d.Validate(context.Background(), "sk-good-1234"); err != nil {
		t.Fatal(err)
	}
	err := d.Validate(context.Background(), testKey)
	var pe *provider.Error
	if !errors.As(err, &pe) || pe.Code != provider.CodeInvalidAPIKey || !strings.Contains(pe.Message, "Incorrect API key provided") {
		t.Fatalf("err %v", err)
	}
	if strings.Contains(err.Error(), "TESTKEY") {
		t.Errorf("leak: %v", err)
	}
}

const sse = "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n" +
	"data: {\"choices\":[{\"delta\":{\"content\":\"Hi \"}}]}\n\n" +
	": keep-alive\n\n" +
	"data: {\"choices\":[{\"delta\":{\"content\":\"there\"},\"finish_reason\":\"stop\"}]}\n\n" +
	"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":5,\"prompt_tokens_details\":{\"cached_tokens\":8}}}\n\n" +
	"data: [DONE]\n\n"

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

var req = provider.Request{Model: "gpt-4.1-mini", System: "You are moon-g.", Messages: []provider.Message{{Role: "user", Text: "hi"}}}

func TestStream(t *testing.T) {
	var body map[string]any
	d, _ := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+testKey {
			t.Errorf("%s %v", r.URL, r.Header)
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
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
	if u := r.usage; u.In != 20 || u.Out != 5 || u.Cached != 8 {
		t.Errorf("usage %+v", u)
	}
	msgs := body["messages"].([]any)
	if body["model"] != "gpt-4.1-mini" || len(msgs) != 2 || msgs[0].(map[string]any)["role"] != "system" || body["stream_options"].(map[string]any)["include_usage"] != true {
		t.Errorf("body %v", body)
	}
}

func TestRetries(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusBadGateway} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			calls := 0
			d, sl := newDriver(t, func(w http.ResponseWriter, _ *http.Request) {
				calls++
				w.WriteHeader(status)
				fmt.Fprint(w, `{"error":"busy"}`)
			})
			_, err := d.Stream(context.Background(), req)
			var pe *provider.Error
			if !errors.As(err, &pe) || pe.Message != "busy" || calls != 4 || fmt.Sprint(*sl) != "[2s 4s 8s]" {
				t.Fatalf("err %v calls %d backoff %v", err, calls, *sl)
			}
		})
	}
	calls := 0
	d, sl := newDriver(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, sse)
	})
	ch, err := d.Stream(context.Background(), req)
	if err != nil || !collect(ch).done || fmt.Sprint(*sl) != "[2s]" {
		t.Fatalf("err %v backoff %v", err, *sl)
	}
}

func TestQuotaIsNotRetried(t *testing.T) {
	d, sl := newDriver(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":"Your team has run out of credits"}`)
	})
	_, err := d.Stream(context.Background(), req)
	var pe *provider.Error
	if !errors.As(err, &pe) || pe.Code != provider.CodeQuotaExceeded || len(*sl) != 0 {
		t.Fatalf("err %v sleeps %v", err, *sl)
	}
}

func TestBrokenStream(t *testing.T) {
	d, _ := newDriver(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\n")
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

func TestStreamGarbage(t *testing.T) {
	d, _ := newDriver(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "data: {oops\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n")
	})
	ch, _ := d.Stream(context.Background(), req)
	r := collect(ch)
	if r.text != "ok" || !r.done || len(r.errors) != 1 || r.errors[0].Code != provider.CodeStreamParse {
		t.Fatalf("%+v", r)
	}
}

func TestEnvKey(t *testing.T) {
	d, _ := newDriver(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, sse) })
	d.Keys = &auth.Keys{Getenv: func(k string) string {
		if k == "OPENAI_API_KEY" {
			return "sk-env-1234"
		}
		return ""
	}}
	if st, _ := d.Check(context.Background()); st.State != provider.StateConnected || st.Plan != "env" || st.Provider != "openai" {
		t.Errorf("%+v", st)
	}
}
