package claudecli

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Access (US-37): the built-in tools claude gets, what runs unasked, and
// that everything else goes to the permission prompt tool.
func TestAccessFlags(t *testing.T) {
	project := t.TempDir()
	abs, _ := filepath.Abs(project)
	in := "(/" + filepath.ToSlash(abs) + "/**)"
	for _, c := range []struct {
		access, tools string
		allowed       []string
		asks          bool
	}{
		{"", "", nil, false},
		{provider.AccessRead, "Read,Grep,Glob", []string{"Read" + in}, false},
		{provider.AccessAsk, "Read,Grep,Glob,Edit,Write,Bash", []string{"Read" + in}, true},
		{provider.AccessWrite, "Read,Grep,Glob,Edit,Write,Bash", []string{"Read" + in, "Edit" + in, "Write" + in}, true},
	} {
		var args []string
		d := helperDriver(t, "testdata/normal.jsonl", &args)
		d.TempDir = t.TempDir()
		d.PermCommand = []string{"/fake/moons", "permission-mcp"}
		r := req
		r.Access, r.Dir = c.access, project
		ch, err := d.Stream(context.Background(), r)
		if err != nil {
			t.Fatalf("%q: %v", c.access, err)
		}
		collect(ch)
		if got, ok := flag(args, "--tools"); !ok || got != c.tools {
			t.Errorf("%q: --tools %q, want %q", c.access, got, c.tools)
		}
		got, _ := flag(args, "--allowedTools")
		if want := strings.Join(c.allowed, ","); got != want {
			t.Errorf("%q: --allowedTools %q, want %q", c.access, got, want)
		}
		if strings.Contains(got, "Bash") {
			t.Errorf("%q: Bash must always be asked: %q", c.access, got)
		}
		if s, ok := flag(args, "--settings"); ok != c.asks || (ok && s != `{"permissions":{"ask":["Bash"]}}`) {
			t.Errorf("%q: --settings %q (set %v), want Bash on the ask list only when Bash is on", c.access, s, ok)
		}
		_, prompts := flag(args, "--permission-prompt-tool")
		if prompts != c.asks {
			t.Errorf("%q: permission prompt tool %v, want %v", c.access, prompts, c.asks)
		}
		if slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, "dangerously") }) {
			t.Errorf("%q: never skip permissions: %v", c.access, args)
		}
	}
}

func TestUnknownAccess(t *testing.T) {
	r := req
	r.Access = "admin"
	if _, err := helperDriver(t, "testdata/normal.jsonl", nil).Stream(context.Background(), r); !provider.IsCode(err, provider.CodeAccessUnsupported) {
		t.Errorf("want %s, got %v", provider.CodeAccessUnsupported, err)
	}
}
