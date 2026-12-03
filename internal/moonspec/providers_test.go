package moonspec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func providerMoon(t *testing.T, extra string) (Loaded, []Issue) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "moon-a")
	os.MkdirAll(dir, 0o755)
	body := "apiVersion: moons/v1\nname: moon-a\ncontext:\n  max_tokens: 100000\ngoals:\n  purpose: P.\n  tasks: [T]\n" + extra
	if err := os.WriteFile(filepath.Join(dir, "moon.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return CheckDir(dir, nil)
}

func TestNewProviders(t *testing.T) {
	ok := map[string]string{
		"provider: openai\n":                                   "subscription",
		"provider: openai\nauth: api_key\n":                    "api_key",
		"provider: gemini\n":                                   "subscription",
		"provider: gemini\nauth: api_key\n":                    "api_key",
		"provider: local\nendpoint: http://localhost:11434\n":  "local",
		"provider: local\nendpoint: https://llm.example/v1\n":  "local",
		"provider: local\nauth: local\nendpoint: http://x:1\n": "local",
		"provider: claude\n":                                   "subscription",
	}
	for extra, auth := range ok {
		l, issues := providerMoon(t, extra)
		if len(issues) > 0 || l.Moon.Auth != auth {
			t.Errorf("%q: auth %q, issues %v", extra, l.Moon.Auth, issues)
		}
	}
	bad := map[string]string{
		"provider: local\n": "needs `endpoint:`",
		"provider: local\nauth: api_key\nendpoint: http://x:1\n": "takes no `auth:`",
		"provider: openai\nendpoint: http://x:1\n":               "only for `provider: local`",
		"provider: gemini\nauth: local\n":                        "`auth: local` is only",
		"provider: local\nendpoint: localhost:11434\n":           "endpoint",
		"provider: mistral\n":                                    "provider",
	}
	for extra, want := range bad {
		_, issues := providerMoon(t, extra)
		var all []string
		for _, is := range issues {
			all = append(all, is.String())
		}
		if !strings.Contains(strings.Join(all, "\n"), want) {
			t.Errorf("%q: want %q in %v", extra, want, all)
		}
	}
}
