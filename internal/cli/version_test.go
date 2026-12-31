package cli

import (
	"encoding/json"
	"testing"
)

func TestResolveVersion(t *testing.T) {
	for _, c := range []struct{ stamped, module, want string }{
		{"0.12.1", "v0.12.0", "0.12.1"},   // a release archive
		{devVersion, "v0.12.1", "0.12.1"}, // go install ...@v0.12.1
		{devVersion, "(devel)", "dev"},    // go run, go test
		{devVersion, "", "dev"},           // no build info
	} {
		if got := resolveVersion(c.stamped, c.module); got != c.want {
			t.Errorf("resolveVersion(%q, %q) = %q, want %q", c.stamped, c.module, got, c.want)
		}
	}
}

// --version and doctor say the same version.
func TestVersionIsReported(t *testing.T) {
	old := Version
	Version = "9.8.7"
	defer func() { Version = old }()
	env := setupEnv(t)
	if code, out, _ := run(env, "--version"); code != ExitOK || out != "moons 9.8.7\n" {
		t.Errorf("--version: exit %d, %q", code, out)
	}
	code, out, _ := run(env, "doctor", "--json")
	var r doctorReport
	if err := json.Unmarshal([]byte(out), &r); err != nil || code != ExitOK || r.Version != "9.8.7" {
		t.Errorf("doctor: exit %d, version %q, %v", code, r.Version, err)
	}
}
