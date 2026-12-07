package geminiapi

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

const testKey = "AIzaTESTKEY0123456789abcdef"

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
		Keys:    &auth.Keys{Backend: memKeyring{"atlana-moons/gemini": testKey}},
		HTTP:    srv.Client(),
		BaseURL: srv.URL,
		Sleep:   func(_ context.Context, d time.Duration) error { sl = append(sl, d); return nil },
	}, &sl
}

// Hand-written from Google's documented SSE stream shape (not a live recording).
const sse = `data: {"candidates":[{"content":{"parts":[{"text":"Hi "}],"role":"model"}}],"usageMetadata":{"promptTokenCount":20},"modelVersion":"gemini-2.5-flash"}

data: {"candidates":[{"content":{"parts":[{"text":"thinking…","thought":true},{"text":"there"}],"role":"model"},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":20,"candidatesTokenCount":5,"thoughtsTokenCount":3,"cachedContentTokenCount":8}}

`

var req = provider.Request{Model: "gemini-2.5-pro", System: "You are moon-g.", MaxOutput: 500,
	Messages: []provider.Message{{Role: "user", Text: "hi"}, {Role: "assistant", Text: "hello"}, {Role: "user", Text: "again"}}}

func collect(ch <-chan provider.Event) (string, *provider.Usage, *provider.Error, bool) {
	var text strings.Builder
	var u *provider.Usage
	var perr *provider.Error
	done := false
	for e := range ch {
		switch e.Kind {
		case provider.EventTextDelta:
			text.WriteString(e.Text)
		case provider.EventUsage:
			u = e.Usage
		case provider.EventDone:
			done = true
		case provider.EventError:
			perr = e.Err
		}
	}
	return text.String(), u, perr, done
}

func TestStream(t *testing.T) {
	var got map[string]any
	d, _ := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/models/gemini-2.5-pro:streamGenerateContent" || r.URL.Query().Get("alt") != "sse" {
			t.Errorf("url %s", r.URL)
		}
		if r.Header.Get("x-goog-api-key") != testKey || strings.Contains(r.URL.String(), testKey) {
			t.Errorf("key not sent in the header only: %s", r.URL)
		}
		json.NewDecoder(r.Body).Decode(&got)
		fmt.Fprint(w, sse)
	})
	ch, err := d.Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	text, u, perr, done := collect(ch)
	if text != "Hi there" || perr != nil || !done || u == nil || u.In != 20 || u.Out != 8 || u.Cached != 8 {
		t.Fatalf("%q %+v %v %v", text, u, perr, done)
	}
	contents := got["contents"].([]any)
	roles := []string{}
	for _, c := range contents {
		roles = append(roles, c.(map[string]any)["role"].(string))
	}
	if strings.Join(roles, ",") != "user,model,user" {
		t.Errorf("roles %v", roles)
	}
	sys := got["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"]
	if sys != "You are moon-g." || got["generationConfig"].(map[string]any)["maxOutputTokens"] != float64(500) {
		t.Errorf("body %v", got)
	}
}

func TestDefaultModel(t *testing.T) {
	d, _ := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/models/"+DefaultModel+":") {
			t.Errorf("path %s", r.URL.Path)
		}
		fmt.Fprint(w, sse)
	})
	ch, _ := d.Stream(context.Background(), provider.Request{Messages: req.Messages[:1]})
	collect(ch)
}

func TestSafetyBlock(t *testing.T) {
	d, _ := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"Par\"}]},\"finishReason\":\"SAFETY\"}]}\n\n")
	})
	ch, _ := d.Stream(context.Background(), req)
	_, _, perr, done := collect(ch)
	if perr == nil || done || !strings.Contains(perr.Message, "SAFETY") {
		t.Errorf("%+v %v", perr, done)
	}
	d, _ = newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: {\"promptFeedback\":{\"blockReason\":\"PROHIBITED_CONTENT\"}}\n\n")
	})
	ch, _ = d.Stream(context.Background(), req)
	if _, _, perr, _ := collect(ch); perr == nil || !strings.Contains(perr.Message, "blocked the prompt") {
		t.Errorf("prompt block: %+v", perr)
	}
}

func TestRetriesAndErrors(t *testing.T) {
	n := 0
	d, sl := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		n++
		if n < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"error":{"code":503,"message":"The model is overloaded.","status":"UNAVAILABLE"}}`)
			return
		}
		fmt.Fprint(w, sse)
	})
	ch, err := d.Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if text, _, _, done := collect(ch); text != "Hi there" || !done || len(*sl) != 2 {
		t.Errorf("%q %v retries %v", text, done, *sl)
	}

	d, _ = newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key. %s","status":"INVALID_ARGUMENT"}}`, r.Header.Get("x-goog-api-key"))
	})
	err = d.Validate(context.Background(), testKey)
	var pe *provider.Error
	if !errors.As(err, &pe) || pe.Code != provider.CodeInvalidAPIKey || strings.Contains(err.Error(), "TESTKEY") {
		t.Errorf("bad key: %v", err)
	}

	d, sl = newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"code":429,"message":"You exceeded your current quota, please check your plan and billing details.","status":"RESOURCE_EXHAUSTED"}}`)
	})
	_, err = d.Stream(context.Background(), req)
	if !errors.As(err, &pe) || pe.Code != provider.CodeQuotaExceeded || len(*sl) != 0 {
		t.Errorf("quota: %v, retries %v", err, *sl)
	}
}

func TestCutOffStream(t *testing.T) {
	d, _ := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"Hi\"}]}}]}\n\n")
	})
	ch, _ := d.Stream(context.Background(), req)
	if _, _, perr, done := collect(ch); perr == nil || done {
		t.Errorf("a stream with no finish must fail: %+v %v", perr, done)
	}
}

func TestEnvKey(t *testing.T) {
	d := &Driver{Keys: &auth.Keys{Backend: memKeyring{}, Getenv: func(k string) string {
		if k == "GEMINI_API_KEY" {
			return "AIza-env-1234"
		}
		return ""
	}}}
	if st, _ := d.Check(context.Background()); st.State != provider.StateConnected || st.Plan != "env" || st.Provider != "gemini" {
		t.Errorf("%+v", st)
	}
}
