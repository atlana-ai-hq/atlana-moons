package codexcli

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

func flagValue(args []string, name string) string {
	i := slices.Index(args, name)
	if i < 0 || i+1 >= len(args) {
		return ""
	}
	return args[i+1]
}

// Access (US-37): the sandbox and folder codex gets for each level.
func TestAccessFlags(t *testing.T) {
	project := t.TempDir()
	for _, c := range []struct {
		access, sandbox string
		inProject       bool
	}{
		{"", "read-only", false},
		{provider.AccessRead, "read-only", true},
		{provider.AccessWrite, "workspace-write", true},
	} {
		var args []string
		d := helper(t, "testdata/hello.ndjson", &args, nil)
		r := req
		r.Access, r.Dir = c.access, project
		if res := run(t, d, r); !res.done || len(res.errors) > 0 {
			t.Fatalf("%q: %+v", c.access, res)
		}
		if got := flagValue(args, "-s"); got != c.sandbox {
			t.Errorf("%q: -s %q, want %q", c.access, got, c.sandbox)
		}
		dir := flagValue(args, "-C")
		if want, _ := filepath.Abs(project); (dir == want) != c.inProject {
			t.Errorf("%q: -C %q (project %q, in project: %v)", c.access, dir, want, c.inProject)
		}
		joined := strings.Join(args, " ")
		tmpOff := strings.Contains(joined, "-c sandbox_workspace_write.exclude_tmpdir_env_var=true") &&
			strings.Contains(joined, "-c sandbox_workspace_write.exclude_slash_tmp=true")
		if want := c.access == provider.AccessWrite; tmpOff != want {
			t.Errorf("%q: $TMPDIR and /tmp excluded %v, want %v: %v", c.access, tmpOff, want, args)
		}
		for _, never := range []string{"dangerously", "bypass", "approval_policy", "danger-full-access"} {
			if strings.Contains(joined, never) {
				t.Errorf("%q: never loosen codex beyond its sandbox (%s): %v", c.access, never, args)
			}
		}
	}
}

func TestAccessAskUnsupported(t *testing.T) {
	d := helper(t, "testdata/hello.ndjson", nil, nil)
	r := req
	r.Access = provider.AccessAsk
	_, err := d.Stream(context.Background(), r)
	if !provider.IsCode(err, provider.CodeAccessUnsupported) {
		t.Errorf("ask must be refused with %s, got %v", provider.CodeAccessUnsupported, err)
	}
}
