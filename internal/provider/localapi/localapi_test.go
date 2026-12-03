package localapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

type server struct {
	*httptest.Server
	usage bool
	body  map[string]any
	auth  string
}

func newServer(t *testing.T, usage bool) *server {
	s := &server{usage: usage}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.auth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"object":"list","data":[{"id":"qwen2.5:7b"},{"id":"llama3.2:3b"}]}`)
		case "/v1/chat/completions":
			json.NewDecoder(r.Body).Decode(&s.body)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hello \"}}]}\n\n")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"there\"}}]}\n\n")
			if s.usage {
				fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":3}}\n\n")
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func collect(t *testing.T, ch <-chan provider.Event) (string, provider.Usage) {
	t.Helper()
	var text strings.Builder
	var u provider.Usage
	done := false
	for e := range ch {
		switch e.Kind {
		case provider.EventTextDelta:
			text.WriteString(e.Text)
		case provider.EventUsage:
			u = *e.Usage
		case provider.EventDone:
			done = true
		case provider.EventError:
			t.Fatalf("error event: %+v", e)
		}
	}
	if !done {
		t.Fatal("no done event")
	}
	return text.String(), u
}

var req = provider.Request{System: "You are moon-l.", Messages: []provider.Message{{Role: "user", Text: "hi there"}}}

func TestBase(t *testing.T) {
	for in, want := range map[string]string{
		"http://localhost:11434":     "http://localhost:11434/v1",
		"http://127.0.0.1:1234/v1/":  "http://127.0.0.1:1234/v1",
		"http://192.168.1.20:8000":   "http://192.168.1.20:8000/v1",
		"http://gpu-box.local:8080":  "http://gpu-box.local:8080/v1",
		"https://llm.example.com/v1": "https://llm.example.com/v1",
		"https://llm.example.com":    "https://llm.example.com/v1",
	} {
		if got, err := Base(in); err != nil || got != want {
			t.Errorf("Base(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"http://llm.example.com", "localhost:11434", "ftp://localhost", "http://8.8.8.8:80"} {
		if _, err := Base(bad); err == nil {
			t.Errorf("Base(%q) accepted", bad)
		}
	}
}

func TestStreamWithUsage(t *testing.T) {
	s := newServer(t, true)
	d := &Driver{Endpoint: s.URL}
	ch, err := d.Stream(context.Background(), provider.Request{Model: "llama3.2:3b", System: req.System, Messages: req.Messages})
	if err != nil {
		t.Fatal(err)
	}
	text, u := collect(t, ch)
	if text != "Hello there" || u.In != 12 || u.Out != 3 || u.Estimated || u.CostUSD != 0 {
		t.Errorf("%q %+v", text, u)
	}
	if s.body["model"] != "llama3.2:3b" || s.auth != "" {
		t.Errorf("body %v, auth %q", s.body, s.auth)
	}
}

func TestStreamEstimatesAndPicksAModel(t *testing.T) {
	s := newServer(t, false)
	d := &Driver{Endpoint: s.URL + "/v1", Getenv: func(k string) string {
		if k == "LOCAL_API_KEY" {
			return "local-secret"
		}
		return ""
	}}
	ch, err := d.Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	_, u := collect(t, ch)
	if !u.Estimated || u.In == 0 || u.Out == 0 {
		t.Errorf("usage not estimated: %+v", u)
	}
	if s.body["model"] != "llama3.2:3b" { // the first in sorted order
		t.Errorf("model %v", s.body["model"])
	}
	if s.auth != "Bearer local-secret" {
		t.Errorf("LOCAL_API_KEY not sent: %q", s.auth)
	}
}

func TestCheck(t *testing.T) {
	s := newServer(t, true)
	st, err := (&Driver{Endpoint: s.URL}).Check(context.Background())
	if err != nil || !st.Connected() || st.Mode != provider.ModeLocal || !strings.Contains(st.Plan, "2 model(s): llama3.2:3b, qwen2.5:7b") || st.Version != s.URL {
		t.Errorf("%+v %v", st, err)
	}
	s.Close()
	st, err = (&Driver{Endpoint: s.URL}).Check(context.Background())
	if err != nil || st.State != provider.StateUnreachable || !strings.Contains(st.Hint, "isn't answering") {
		t.Errorf("down: %+v %v", st, err)
	}
	st, _ = (&Driver{Endpoint: "http://llm.example.com"}).Check(context.Background())
	if st.State != provider.StateError || !strings.Contains(st.Hint, "use https") {
		t.Errorf("public http: %+v", st)
	}
}

func TestNoModelAnywhere(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"data":[]}`) }))
	t.Cleanup(srv.Close)
	if _, err := (&Driver{Endpoint: srv.URL}).Stream(context.Background(), req); err == nil || !strings.Contains(err.Error(), "set `model:`") {
		t.Errorf("%v", err)
	}
	if got := ModelsText(nil); !strings.Contains(got, "ollama pull") {
		t.Errorf("%q", got)
	}
	if got := ModelsText([]string{"a", "b", "c", "d", "e", "f"}); got != "6 model(s): a, b, c, d, e, …" {
		t.Errorf("%q", got)
	}
}
