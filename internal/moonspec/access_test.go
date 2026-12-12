package moonspec

import (
	"strings"
	"testing"
)

func loadOne(t *testing.T, yaml string) *Result {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, map[string]string{"moons/a/moon.yaml": yaml})
	return load(t, Root{dir, SourceProject})
}

func TestAccessValues(t *testing.T) {
	for _, access := range []string{"read", "ask", "write"} {
		res := loadOne(t, moon("moon-a", "access: "+access+"\n"))
		if !res.OK() || res.Moons[0].Moon.Access != access {
			t.Errorf("%s: issues %v", access, res.Issues)
		}
	}
	for _, extra := range []string{"access: bogus\n", "access: Write\n", "access: \"\"\n", "access:\n", "access: [read]\n"} {
		res := loadOne(t, moon("moon-a", extra))
		if len(res.Issues) != 1 || res.Issues[0].Field != "access" || res.Issues[0].Code != CodeInvalidAccess {
			t.Errorf("%q: want one %s issue, got %+v", extra, CodeInvalidAccess, res.Issues)
		}
	}
}

func TestNoAccess(t *testing.T) {
	res := loadOne(t, strings.Replace(moon("moon-a", "role: watcher\n"), "provider: claude", "provider: grok", 1))
	if !res.OK() || res.Moons[0].Moon.Access != "" {
		t.Errorf("a moon without access loads as before: %v", res.Issues)
	}
}

func TestAccessByRole(t *testing.T) {
	allowed := map[string]string{"": "read ask write", "worker": "read ask write", "watcher": "read", "orchestrator": "read"}
	for role, can := range allowed {
		for _, access := range []string{"read", "ask", "write"} {
			extra := "access: " + access + "\n"
			if role != "" {
				extra += "role: " + role + "\n"
			}
			res := loadOne(t, moon("moon-a", extra))
			if strings.Contains(can, access) {
				if !res.OK() {
					t.Errorf("role %q access %s: %v", role, access, res.Issues)
				}
				continue
			}
			if len(res.Issues) != 1 || res.Issues[0].Code != CodeInvalidAccess || res.Issues[0].Field != "access" {
				t.Errorf("role %q access %s: want one %s issue, got %+v", role, access, CodeInvalidAccess, res.Issues)
			}
		}
	}
	// An invalid role is reported once, not again for access.
	res := loadOne(t, moon("moon-a", "role: boss\naccess: write\n"))
	if len(res.Issues) != 1 || res.Issues[0].Code != CodeInvalidRole {
		t.Errorf("want only %s, got %+v", CodeInvalidRole, res.Issues)
	}
}

func TestAccessByProvider(t *testing.T) {
	for _, c := range []struct {
		provider string
		can      string
	}{
		{"provider: claude\n", "read ask write"},
		{"provider: claude\nauth: api_key\n", ""},
		{"provider: openai\n", "read write"},
		{"provider: openai\nauth: api_key\n", ""},
		{"provider: grok\n", ""},
		{"provider: grok\nauth: api_key\n", ""},
		{"provider: opencode\n", ""},
		{"provider: gemini\n", ""},
		{"provider: openrouter\n", ""},
		{"provider: local\nendpoint: http://localhost:11434\n", ""},
	} {
		for _, access := range []string{"read", "ask", "write"} {
			yaml := strings.Replace(moon("moon-a", "access: "+access+"\n"), "provider: claude\n", c.provider, 1)
			res := loadOne(t, yaml)
			if strings.Contains(c.can, access) {
				if !res.OK() {
					t.Errorf("%q %s: %v", c.provider, access, res.Issues)
				}
				continue
			}
			if len(res.Issues) != 1 || res.Issues[0].Code != CodeAccessUnsupported || res.Issues[0].Field != "access" {
				t.Errorf("%q %s: want one %s issue, got %+v", c.provider, access, CodeAccessUnsupported, res.Issues)
				continue
			}
			if !strings.Contains(res.Issues[0].Message, "claude") {
				t.Errorf("%q %s: the message should name the providers that can: %q", c.provider, access, res.Issues[0].Message)
			}
		}
	}
}

func TestAccessChecksFallbacks(t *testing.T) {
	res := loadOne(t, moon("moon-a", "access: ask\nfallback:\n  - model: claude-haiku-5-5\n  - provider: openai\n  - provider: grok\n"))
	if len(res.Issues) != 2 || res.Issues[0].Field != "fallback.1" || res.Issues[1].Field != "fallback.2" {
		t.Fatalf("want fallback.1 and fallback.2 refused, got %+v", res.Issues)
	}
	for _, is := range res.Issues {
		if is.Code != CodeAccessUnsupported {
			t.Errorf("code %q", is.Code)
		}
	}
	res = loadOne(t, moon("moon-a", "access: write\nfallback:\n  - provider: openai\n"))
	if !res.OK() {
		t.Errorf("codex can write: %v", res.Issues)
	}
}
