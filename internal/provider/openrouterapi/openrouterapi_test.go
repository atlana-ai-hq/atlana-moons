package openrouterapi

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

const testKey = "sk-or-v1-TESTKEY0123456789abcdef"

type memKeyring map[string]string

func (m memKeyring) Get(s, a string) (string, error) {
	if v, ok := m[s+"/"+a]; ok {
		return v, nil
	}
	return "", auth.ErrNotFound
}
func (m memKeyring) Set(s, a, v string) error { m[s+"/"+a] = v; return nil }
func (m memKeyring) Delete(s, a string) error { delete(m, s+"/"+a); return nil }

func newDriver(t *testing.T, h http.HandlerFunc) *Driver {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Driver{
		Keys:    &auth.Keys{Backend: memKeyring{"atlana-moons/openrouter": testKey}},
		HTTP:    srv.Client(),
		BaseURL: srv.URL,
		Sleep:   func(context.Context, time.Duration) error { return nil },
	}
}

func req() provider.Request {
	return provider.Request{Model: "meta-llama/llama-3.3-70b-instruct:free", Messages: []provider.Message{{Role: "user", Text: "hi"}}}
}

func collect(t *testing.T, ch <-chan provider.Event) (string, *provider.Usage, *provider.Error) {
	t.Helper()
	var b strings.Builder
	var u *provider.Usage
	var e *provider.Error
	for ev := range ch {
		switch ev.Kind {
		case provider.EventTextDelta:
			b.WriteString(ev.Text)
		case provider.EventUsage:
			u = ev.Usage
		case provider.EventError:
			e = ev.Err
		}
	}
	return b.String(), u, e
}

func TestStreamSendsModelHeadersAndReadsCost(t *testing.T) {
	d := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+testKey {
			t.Errorf("%s auth %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		if r.Header.Get("X-Title") != "moons" || !strings.HasPrefix(r.Header.Get("HTTP-Referer"), "https://atlana-website.vercel.app/") {
			t.Errorf("attribution headers %v", r.Header)
		}
		var body struct {
			Model string `json:"model"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if body.Model != "meta-llama/llama-3.3-70b-instruct:free" {
			t.Errorf("model %q", body.Model)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hi \"}}]}\n\n"+
			": OPENROUTER PROCESSING\n\n"+
			"data: {\"choices\":[{\"delta\":{\"content\":\"there\"},\"finish_reason\":\"stop\"}]}\n\n"+
			"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":3,\"cost\":0.00042}}\n\n"+
			"data: [DONE]\n\n")
	})
	ch, err := d.Stream(context.Background(), req())
	if err != nil {
		t.Fatal(err)
	}
	txt, u, perr := collect(t, ch)
	if perr != nil || txt != "Hi there" || u == nil || u.In != 12 || u.Out != 3 || u.CostUSD != 0.00042 {
		t.Fatalf("txt %q usage %+v err %v", txt, u, perr)
	}
}

func TestDefaultModel(t *testing.T) {
	d := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if body.Model != DefaultModel {
			t.Errorf("model %q", body.Model)
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n")
	})
	r := req()
	r.Model = ""
	ch, _ := d.Stream(context.Background(), r)
	if txt, _, _ := collect(t, ch); txt != "ok" {
		t.Fatalf("%q", txt)
	}
}

func TestErrorsMapToCodes(t *testing.T) {
	cases := map[int]provider.Code{
		http.StatusUnauthorized:       provider.CodeInvalidAPIKey,
		http.StatusPaymentRequired:    provider.CodeQuotaExceeded,
		http.StatusTooManyRequests:    provider.CodeRateLimited,
		http.StatusServiceUnavailable: provider.CodeUnavailable,
	}
	for status, want := range cases {
		d := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error":{"code":%d,"message":"failed for key %s"}}`, status, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		})
		ch, err := d.Stream(context.Background(), req())
		var perr *provider.Error
		if err != nil {
			errors.As(err, &perr)
		} else {
			_, _, perr = collect(t, ch)
		}
		if perr == nil || perr.Code != want {
			t.Errorf("%d: got %+v want %s", status, perr, want)
			continue
		}
		if strings.Contains(perr.Message, "TESTKEY") {
			t.Errorf("%d: key leaked: %q", status, perr.Message)
		}
	}
}

func TestValidateUsesKeyEndpoint(t *testing.T) {
	d := newDriver(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/key" || r.Method != http.MethodGet {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"message":"No auth credentials found"}}`)
			return
		}
		fmt.Fprint(w, `{"data":{"label":"x"}}`)
	})
	if err := d.Validate(context.Background(), "good"); err != nil {
		t.Fatal(err)
	}
	if err := d.Validate(context.Background(), "bad"); err == nil {
		t.Fatal("bad key accepted")
	}
}

func TestNoKey(t *testing.T) {
	d := &Driver{Keys: &auth.Keys{Backend: memKeyring{}}}
	if _, err := d.Stream(context.Background(), req()); err == nil {
		t.Fatal("streamed without a key")
	}
	st, _ := d.Check(context.Background())
	if st.Connected() || !strings.Contains(st.Hint, "openrouter") {
		t.Errorf("status %+v", st)
	}
}
