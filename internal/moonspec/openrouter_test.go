package moonspec

import (
	"strings"
	"testing"
)

func TestOpenRouterProvider(t *testing.T) {
	for _, extra := range []string{
		"provider: openrouter\nmodel: meta-llama/llama-3.3-70b-instruct:free\n",
		"provider: openrouter\nauth: api_key\n",
	} {
		l, issues := providerMoon(t, extra)
		if len(issues) > 0 || !l.Valid || l.Moon.Provider != "openrouter" || l.Moon.Auth != "api_key" {
			t.Errorf("%q: %+v %v", extra, l.Moon, issues)
		}
	}
	_, issues := providerMoon(t, "provider: openrouter\nauth: subscription\n")
	if len(issues) == 0 || !strings.Contains(issues[0].String(), "OpenRouter needs an API key") {
		t.Errorf("subscription accepted: %v", issues)
	}
	_, issues = providerMoon(t, "provider: openrouter\nendpoint: http://x:1\n")
	if len(issues) == 0 {
		t.Error("endpoint accepted")
	}
}

func TestOpenRouterFallback(t *testing.T) {
	l, issues := providerMoon(t, "provider: claude\nfallback:\n  - provider: openrouter\n    model: deepseek/deepseek-chat:free\n")
	if len(issues) > 0 || l.Moon.Fallback[0] != (Fallback{Provider: "openrouter", Auth: "api_key", Model: "deepseek/deepseek-chat:free"}) {
		t.Fatalf("%+v %v", l.Moon.Fallback, issues)
	}
	fb, err := ParseFallback([]string{"openrouter/meta-llama/llama-3.3-70b-instruct:free"}, Moon{Provider: "claude"})
	if err != nil || fb[0].Auth != "api_key" || fb[0].Model != "meta-llama/llama-3.3-70b-instruct:free" {
		t.Fatalf("%+v %v", fb, err)
	}
}
