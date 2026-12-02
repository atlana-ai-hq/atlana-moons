package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/anthropicapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/claudecli"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/xaiapi"
)

const goodKey, badKey = "xai-GOOD-0123456789", "xai-BAD-0123456789"

// fakeKeyring stands in for the OS keychain; the real one is never used in tests.
type fakeKeyring struct {
	m      map[string]string
	broken bool
}

func (f *fakeKeyring) Get(s, a string) (string, error) {
	if f.broken {
		return "", errors.New("no secret service")
	}
	if v, ok := f.m[s+"/"+a]; ok {
		return v, nil
	}
	return "", auth.ErrNotFound
}

func (f *fakeKeyring) Set(s, a, v string) error {
	if f.broken {
		return errors.New("no secret service")
	}
	f.m[s+"/"+a] = v
	return nil
}

func (f *fakeKeyring) Delete(s, a string) error {
	if _, ok := f.m[s+"/"+a]; !ok {
		return auth.ErrNotFound
	}
	delete(f.m, s+"/"+a)
	return nil
}

// fakeXAI answers like xAI: 200 for goodKey, 400 "Incorrect API key" otherwise.
func fakeXAI(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+goodKey {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, `{"code":"Client specified an invalid argument","error":"Incorrect API key provided: %s."}`, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			return
		}
		fmt.Fprint(w, `{"data":[]}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func keyApp(t *testing.T, kr *fakeKeyring, stdin string) (*App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	srv := fakeXAI(t)
	keys := &auth.Keys{Backend: kr, Getenv: func(string) string { return "" }}
	env := claudeEnv(t, "connected")
	env.Keys = keys
	nosleep := func(context.Context, time.Duration) error { return nil }
	var o, e bytes.Buffer
	return &App{
		Stdout: &o, Stderr: &e, Stdin: strings.NewReader(stdin), Env: env,
		Drivers: []provider.Driver{
			&claudecli.Driver{LookPath: env.LookPath, Run: env.Run},
			&anthropicapi.Driver{Keys: keys, BaseURL: srv.URL, Sleep: nosleep},
			&xaiapi.Driver{Keys: keys, HTTP: srv.Client(), BaseURL: srv.URL, Sleep: nosleep},
		},
	}, &o, &e
}

// noKeyOnDisk fails if the key shows up in any file under dir.
func noKeyOnDisk(t *testing.T, dir, key string) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(key)) {
				t.Errorf("%s holds the key", p)
			}
		}
		return nil
	})
}

func TestLoginAPIKeySaves(t *testing.T) {
	kr := &fakeKeyring{m: map[string]string{}}
	a, o, e := keyApp(t, kr, goodKey+"\n")
	if code := a.Run([]string{"login", "--api-key", "xai"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, e)
	}
	if kr.m["atlana-moons/xai"] != goodKey {
		t.Errorf("keychain %v", kr.m)
	}
	if !strings.Contains(o.String(), "saved in the OS keychain") || !strings.Contains(e.String(), "input is hidden") {
		t.Errorf("out %q err %q", o, e)
	}
	if strings.Contains(o.String()+e.String(), goodKey) {
		t.Error("the key is printed")
	}
	noKeyOnDisk(t, a.Env.ConfigDir, goodKey)

	// It now shows as connected, from the keychain.
	o.Reset()
	if code := a.Run([]string{"login", "grok"}); code != ExitNotConnected && code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(o.String(), "xai-api keychain") {
		t.Errorf("status: %s", o)
	}
	golden(t, "login-api-key", o.String())

	// Logout removes it from the keychain.
	if code := a.Run([]string{"logout", "grok"}); code != ExitOK {
		t.Fatalf("logout %d", code)
	}
	if _, ok := kr.m["atlana-moons/xai"]; ok {
		t.Error("logout left the key in the keychain")
	}
}

func TestLoginAPIKeyRejected(t *testing.T) {
	kr := &fakeKeyring{m: map[string]string{}}
	a, o, e := keyApp(t, kr, badKey+"\n")
	if code := a.Run([]string{"login", "--api-key", "grok"}); code != ExitError {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(e.String(), "xai rejected the key: Incorrect API key provided") {
		t.Errorf("the provider's error must be shown: %q", e)
	}
	if strings.Contains(o.String()+e.String(), badKey) {
		t.Errorf("the key is printed: %q", e)
	}
	if len(kr.m) != 0 {
		t.Errorf("a rejected key was stored: %v", kr.m)
	}
}

func TestLoginAPIKeyErrors(t *testing.T) {
	a, _, e := keyApp(t, &fakeKeyring{broken: true}, goodKey+"\n")
	if code := a.Run([]string{"login", "--api-key", "xai"}); code != ExitError || !strings.Contains(e.String(), "need a keychain") {
		t.Errorf("no keychain: %d %q", code, e)
	}
	a, _, _ = keyApp(t, &fakeKeyring{m: map[string]string{}}, "\n")
	if code := a.Run([]string{"login", "--api-key", "xai"}); code != ExitInvalid {
		t.Errorf("empty key: %d", code)
	}
	a, _, e = keyApp(t, &fakeKeyring{m: map[string]string{}}, goodKey)
	if code := a.Run([]string{"login", "--api-key", "opencode"}); code != ExitInvalid || !strings.Contains(e.String(), "anthropic, xai") {
		t.Errorf("unknown api: %d %q", code, e)
	}
}

func TestReadSecret(t *testing.T) {
	b, err := readSecret(strings.NewReader("  xai-abc  \r\nrest"))
	if err != nil || string(b) != "xai-abc" {
		t.Fatalf("%q %v", b, err)
	}
	if _, err := readSecret(nil); err == nil {
		t.Error("nil stdin must fail")
	}
}

// TestAPIKeyMoon checks that a moon with auth: api_key gets the HTTP driver.
func TestAPIKeyMoon(t *testing.T) {
	env := tuiEnv(t)
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/moon-k/moon.yaml": strings.Replace(moonFile("moon-k", "grok-4"), "provider: claude", "provider: grok\nauth: api_key", 1),
	})
	var o, e bytes.Buffer
	var got tea.Model
	a := &App{Stdout: &o, Stderr: &e, Env: env, RunProgram: func(m tea.Model) error { got = m; return nil }}
	if code := a.Run(nil); code != ExitOK {
		t.Fatalf("exit %d: %s", code, e.String())
	}
	if strings.Contains(e.String(), "moon-k") || !strings.Contains(got.View().Content, "moon-k") {
		t.Errorf("moon-k must load with xai-api: %s", e.String())
	}
	for _, d := range a.drivers() {
		if d.Provider() == "grok" && driverMode(d) == provider.ModeAPIKey && d.ID() != "xai-api" {
			t.Errorf("grok api_key driver is %s", d.ID())
		}
	}
}
