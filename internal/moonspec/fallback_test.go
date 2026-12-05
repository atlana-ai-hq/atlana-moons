package moonspec

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestFallbackValid(t *testing.T) {
	l, issues := providerMoon(t, `provider: opencode
model: opencode/deepseek-free
fallback:
  - model: ollama/qwen3:8b
  - provider: claude
  - provider: local
    endpoint: http://localhost:11434
    model: qwen3:8b
  - provider: openai
    auth: api_key
    model: gpt-5.4-mini
`)
	if len(issues) > 0 {
		t.Fatalf("issues: %v", issues)
	}
	want := []Fallback{
		{Provider: "opencode", Auth: "subscription", Model: "ollama/qwen3:8b"},
		{Provider: "claude", Auth: "subscription"},
		{Provider: "local", Auth: "local", Model: "qwen3:8b", Endpoint: "http://localhost:11434"},
		{Provider: "openai", Auth: "api_key", Model: "gpt-5.4-mini"},
	}
	if len(l.Moon.Fallback) != len(want) {
		t.Fatalf("got %+v", l.Moon.Fallback)
	}
	for i := range want {
		if l.Moon.Fallback[i] != want[i] {
			t.Errorf("%d: got %+v want %+v", i, l.Moon.Fallback[i], want[i])
		}
	}
}

func TestFallbackInheritsLocalEndpointAndAPIKeyAuth(t *testing.T) {
	l, issues := providerMoon(t, "provider: local\nendpoint: http://x:1\nmodel: a\nfallback:\n  - model: b\n")
	if len(issues) > 0 || l.Moon.Fallback[0] != (Fallback{Provider: "local", Auth: "local", Model: "b", Endpoint: "http://x:1"}) {
		t.Fatalf("got %+v %v", l.Moon.Fallback, issues)
	}
	l, issues = providerMoon(t, "provider: openai\nauth: api_key\nmodel: a\nfallback:\n  - model: b\n")
	if len(issues) > 0 || l.Moon.Fallback[0].Auth != "api_key" {
		t.Fatalf("got %+v %v", l.Moon.Fallback, issues)
	}
}

func TestFallbackErrors(t *testing.T) {
	bad := map[string]string{
		"provider: claude\nfallback: claude\n":                                      "want array",
		"provider: claude\nfallback:\n  - gpt\n":                                    "want object",
		"provider: claude\nfallback:\n  - provider: mistral\n":                      "fallback.0.provider",
		"provider: claude\nfallback:\n  - provider: local\n":                        "fallback.0.endpoint",
		"provider: claude\nfallback:\n  - provider: local\n    endpoint: x:1\n":     "does not match pattern",
		"provider: claude\nfallback:\n  - provider: grok\n    endpoint: http://x\n": "only for `provider: local`",
		"provider: claude\nfallback:\n  - provider: grok\n    auth: local\n":        "fallback.0.auth",
		"provider: claude\nfallback:\n  - provider: grok\n    tools: x\n":           "additional properties 'tools'",
		"provider: claude\nfallback:\n  - model: 3\n":                               "want string",
		"provider: claude\nmodel: m\nfallback:\n  - model: m\n":                     "same as the moon's own model",
		"provider: claude\nfallback:\n  - model: a\n  - model: a\n":                 "same as fallback.0",
		"provider: claude\nfallback:\n" + strings.Repeat("  - model: x\n", 0) + "  - model: a\n  - model: b\n  - model: c\n  - model: d\n  - model: e\n  - model: f\n": "maxItems",
	}
	for extra, want := range bad {
		l, issues := providerMoon(t, extra)
		var all []string
		for _, is := range issues {
			all = append(all, is.String())
		}
		if !strings.Contains(strings.Join(all, "\n"), want) {
			t.Errorf("%q: want %q in %v", extra, want, all)
		}
		if l.Valid {
			t.Errorf("%q: still valid", extra)
		}
	}
}

func TestFallbackYAMLRoundTrip(t *testing.T) {
	in := Moon{Provider: "opencode", Fallback: []Fallback{{Model: "a"}, {Provider: "local", Endpoint: "http://x:1"}}}
	b, err := yaml.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out Moon
	if err := yaml.Unmarshal(b, &out); err != nil || len(out.Fallback) != 2 || out.Fallback[1].Endpoint != "http://x:1" {
		t.Fatalf("%v %+v\n%s", err, out.Fallback, b)
	}
}
