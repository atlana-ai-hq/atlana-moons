package sources

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRequestLimitIsExplained(t *testing.T) {
	in := func(d time.Duration) string { return fmt.Sprint(time.Now().Add(d).Unix()) }
	for _, c := range []struct {
		name, token string
		status      int
		headers     map[string]string
		want        string
		not         string
	}{
		{"no token", "", 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": in(9*time.Minute + 30*time.Second)}, "try again in 10 min, or set GITHUB_TOKEN", "Forbidden"},
		{"token", "tok", 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": in(9*time.Minute + 30*time.Second)}, "try again in 10 min", "GITHUB_TOKEN"},
		{"429", "", 429, nil, "try again later", "GITHUB_TOKEN"},
		{"too fast", "", 403, map[string]string{"Retry-After": "60", "X-RateLimit-Remaining": "40"}, "try again in 1 min", "GITHUB_TOKEN"},
		{"reset in the past", "", 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": in(-time.Hour)}, "try again later, or set GITHUB_TOKEN", " min"},
		{"nonsense reset", "", 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "99999999999999"}, "try again later", " min"},
		{"another 403", "", 403, map[string]string{"X-RateLimit-Remaining": "12", "X-RateLimit-Reset": in(time.Minute)}, "GitHub answered 403 Forbidden", "try again"},
		{"plain 403", "", 403, nil, "GitHub answered 403 Forbidden", "try again"},
		{"500", "", 500, map[string]string{"X-RateLimit-Remaining": "0"}, "GitHub answered 500", "try again"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				for k, v := range c.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(c.status)
			}))
			defer srv.Close()
			u, _ := url.Parse(srv.URL)
			f := &Fetcher{API: srv.URL, Code: srv.URL, Hosts: []string{u.Host}, Token: c.token}
			_, err := f.Resolve(context.Background(), Ref{Owner: "o", Repo: "r"})
			if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), c.not) {
				t.Fatalf("got %v, want %q without %q", err, c.want, c.not)
			}
		})
	}
}
