package localapi

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// recorder is a RoundTripper standing in for a public server.
type recorder struct {
	n    atomic.Int32
	auth atomic.Value
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.n.Add(1)
	r.auth.Store(req.Header.Get("Authorization"))
	body := `data: {"choices":[{"delta":{"content":"hi"}}]}` + "\n\ndata: [DONE]\n\n"
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func key(k string) string {
	if k == "LOCAL_API_KEY" {
		return "sk-local"
	}
	return ""
}

func TestPublicEndpointNeedsApproval(t *testing.T) {
	r := &recorder{}
	r2 := req
	r2.Model = "m"
	d := &Driver{Endpoint: "https://llm.example.com", HTTP: &http.Client{Transport: r}, Getenv: key}
	if _, err := d.Stream(context.Background(), r2); err == nil || !strings.Contains(err.Error(), "approved") {
		t.Fatalf("no approver: %v", err)
	}
	asked := 0
	d = &Driver{Endpoint: "https://llm.example.com", HTTP: &http.Client{Transport: r}, Getenv: key,
		Approve: func(_ context.Context, e string, ask bool) (bool, error) {
			if ask {
				asked++
			}
			return false, nil
		}}
	if _, err := d.Stream(context.Background(), r2); err == nil {
		t.Fatal("declined endpoint was used")
	}
	if st, _ := d.Check(context.Background()); st.State != "error" {
		t.Errorf("check of an unapproved endpoint: %+v", st)
	}
	if r.n.Load() != 0 {
		t.Fatalf("an unapproved endpoint got %d requests", r.n.Load())
	}
	if asked != 1 {
		t.Errorf("asked %d, want 1 (Check must not ask)", asked)
	}
	d.Approve = func(context.Context, string, bool) (bool, error) { return true, nil }
	ch, err := d.Stream(context.Background(), r2)
	if err != nil {
		t.Fatal(err)
	}
	for range ch {
	}
	if r.n.Load() != 1 || r.auth.Load() != "Bearer sk-local" {
		t.Errorf("approved endpoint: %d requests, auth %v", r.n.Load(), r.auth.Load())
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	var hit atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit.Add(1) }))
	defer elsewhere.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer src.Close()
	r2 := req
	r2.Model = "m"
	d := &Driver{Endpoint: src.URL, Getenv: key, Sleep: func(context.Context, time.Duration) error { return nil }}
	ch, err := d.Stream(context.Background(), r2)
	if err == nil {
		for range ch {
		}
	}
	if _, err := d.Models(context.Background()); err == nil {
		t.Error("a redirected model list was accepted")
	}
	if hit.Load() != 0 {
		t.Fatalf("the redirect target got %d requests", hit.Load())
	}
}

func TestPrivateNameMustResolvePrivate(t *testing.T) {
	srv := newServer(t, true)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	old := lookupIP
	t.Cleanup(func() { lookupIP = old })
	lookupIP = func(_ context.Context, host string) ([]net.IPAddr, error) {
		switch host {
		case "rebound.local":
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		case "mixed.internal":
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}, {IP: net.ParseIP("8.8.8.8")}}, nil
		case "box.local":
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
		}
		return nil, errors.New("unknown host")
	}
	for _, host := range []string{"rebound.local", "mixed.internal"} {
		d := &Driver{Endpoint: "http://" + host + ":" + port, Getenv: key}
		_, err := d.Models(context.Background())
		if err == nil || !strings.Contains(err.Error(), "isn't a local or private address") {
			t.Errorf("%s: %v", host, err)
		}
	}
	if srv.auth != "" {
		t.Fatalf("the key left: %q", srv.auth)
	}
	d := &Driver{Endpoint: "http://box.local:" + port, Getenv: key}
	if m, err := d.Models(context.Background()); err != nil || len(m) != 2 {
		t.Fatalf("a private name that resolves privately: %v %v", m, err)
	}
}

func TestLocal(t *testing.T) {
	for e, want := range map[string]bool{
		"http://127.0.0.1:11434": true, "http://localhost:1234": true, "http://10.0.0.5": true,
		"http://box.local": true, "https://llm.example.com": false, "https://8.8.8.8": false, "::bad": false,
	} {
		if got := Local(e); got != want {
			t.Errorf("Local(%q) = %v", e, got)
		}
	}
}
