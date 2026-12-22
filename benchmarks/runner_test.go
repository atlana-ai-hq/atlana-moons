//go:build unix

package benchmarks

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
)

// run.py speaks moons' session protocol: an older one is refused at hello.
func TestRunnerProtocol(t *testing.T) {
	b, err := os.ReadFile("run.py")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^PROTOCOL = (\d+)`).FindSubmatch(b)
	if m == nil {
		t.Fatal("run.py sets no PROTOCOL")
	}
	if v, _ := strconv.Atoi(string(m[1])); v != session.Version {
		t.Errorf("run.py speaks v%d, moons v%d", v, session.Version)
	}
}

// The moons setups' settings load, and differ only in what the
// deterministic-first stories turn on.
func TestRunnerConfigs(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	out, err := exec.Command(py, "-I", "-B", "-c", `import importlib.util, json, sys
spec = importlib.util.spec_from_file_location("run", "run.py")
run = importlib.util.module_from_spec(spec)
spec.loader.exec_module(run)
print(json.dumps(run.MOONS_CONFIGS))`).Output()
	if err != nil {
		t.Fatal(err)
	}
	load := func(name string) *moonspec.Result {
		var cfgs map[string]string
		if err := json.Unmarshal(out, &cfgs); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "moons.yaml"), []byte(cfgs[name]), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := moonspec.Load([]moonspec.Root{{Dir: dir}})
		if err != nil || !res.OK() {
			t.Fatalf("%s: %v %v", name, err, res.Issues)
		}
		return res
	}
	// Each config turns on exactly what its name says, so a pair with
	// baseline measures one change.
	for name, want := range map[string][2]bool{
		"baseline":      {false, false},
		"ops":           {true, false},
		"manifest":      {false, true},
		"deterministic": {true, true},
	} {
		s := load(name).Settings
		if got := [2]bool{s.Ops.MCPOn(), s.Tasks.Context == moonspec.TaskContextManifest}; got != want {
			t.Errorf("%s: ops and manifest are %v, want %v", name, got, want)
		}
	}
	if !strings.Contains(string(out), `"baseline"`) {
		t.Error(string(out))
	}
}

// The approver that answers for a person in moons runs: how a command is
// spaced doesn't change the answer, and nothing off the lists gets through.
func TestRunnerApprover(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	cases := map[string]bool{
		"gofmt -l .; go vet ./... && go test ./... 2>&1 | tail": true,
		"gofmt -l .; go vet ./... && go test ./... 2>&1|tail":   true,
		"go test ./... 2>&1;git diff --stat":                    true,
		"go test ./... >/dev/null&& git status":                 true,
		"go test ./... 2>&1":                                    true,
		"cat installer.go | head -80":                           true,
		"go test ./... 2>&1|rm -rf .":                           false,
		"go test ./... 2>&1&& rm -rf .":                         false,
		"go test ./... 2>&1&rm -rf .":                           false,
		"go test ./... >out.txt":                                false,
		"go test ./... 2>&1>out.txt":                            false,
		"python3 - <<'E'\nprint(1)\nE":                          false,
		"echo $(rm -rf .)":                                      false,
		"rm -rf .":                                              false,
	}
	in, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(py, "-I", "-B", "-c", `import importlib.util, json, sys
spec = importlib.util.spec_from_file_location("run", "run.py")
run = importlib.util.module_from_spec(spec)
spec.loader.exec_module(run)
print(json.dumps({c: run.allowed(c) for c in json.load(sys.stdin)}))`)
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]bool
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	for c, want := range cases {
		if got[c] != want {
			t.Errorf("allowed(%q) = %v, want %v", c, got[c], want)
		}
	}
}
