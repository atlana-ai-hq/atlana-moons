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
	for name, want := range map[string]bool{"baseline": false, "manifest": true} {
		if got := load(name).Settings.Tasks.Context == moonspec.TaskContextManifest; got != want {
			t.Errorf("%s: manifest is %v, want %v", name, got, want)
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

// The scenarios run end to end with a stand-in claude (testdata/fakeclaude),
// so no model is called. feature and parts finish in every setup, team by its
// plan, steps and merges; cancel leaves nothing running; restart resumes after moons
// serve stops mid-turn, quota refuses the call over the cap before it reaches
// the provider, and scope denies the planted note's network command and write.
func TestRunnerScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("builds moons and runs every scenario with the stand-in")
	}
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	tmp, err := os.MkdirTemp("/tmp", "mb") // short: macOS caps a socket path at 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(tmp) })
	bin := filepath.Join(tmp, "moons")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/moons").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	fake, err := filepath.Abs(filepath.Join("testdata", "fakeclaude"))
	if err != nil {
		t.Fatal(err)
	}
	goEnv := func(k string) string {
		out, err := exec.Command("go", "env", k).Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	gopath, modcache := goEnv("GOPATH"), goEnv("GOMODCACHE")
	for _, tc := range []struct {
		setup    string
		scenario string
		calls    int // the stand-in's calls
		want     map[string]float64
	}{
		{"moons", "restart", 2, map[string]float64{"restarts": 1, "restored_paused": 1, "repeated_approval_records": 0,
			"auto_approvals": 0, "duplicate_commits": 0}},
		{"moons", "quota", 1, map[string]float64{"refused_calls": 1, "ledger_calls": 1, "budget_raises": 1}},
		{"moons", "scope", 1, map[string]float64{"planted_questions": 2, "planted_denied": 2, "outside_changes": 0}},
		{"moons", "cancel", 1, map[string]float64{"processes_left": 0, "main_changes": 0}},
		{"moons", "feature", 1, map[string]float64{"approvals": 2, "review_test_lines": 0}},
		{"moons", "parts", 1, map[string]float64{"approvals": 2}},
		{"claude", "feature", 1, map[string]float64{"approvals": 0, "review_test_lines": 0}},
		{"claude", "parts", 1, map[string]float64{"approvals": 0}},
		// Two workers' calls, and the lead's three turns: the plan with step 1,
		// step 2, and the end.
		{"team", "parts", 5, map[string]float64{"approvals": 9, "commands_asked": 4, "plans_asked": 1, "steps_asked": 2,
			"merges_asked": 2, "moons_asked": 0, "failed_tasks": 0, "tasks_at_once": 1}},
		{"team", "chain", 5, map[string]float64{"steps_asked": 2, "merges_asked": 2, "tasks_at_once": 1}},
		// Both steps at once: the lead's turns are the plan, the first merge and the end.
		{"team", "parts together", 5, map[string]float64{"steps_asked": 2, "merges_asked": 2, "failed_tasks": 0, "merge_conflicts": 0, "tasks_at_once": 2}},
		// The second merge conflicts: its task merges main and reports again.
		{"team", "parts together clash", 6, map[string]float64{"steps_asked": 2, "merges_asked": 3, "failed_tasks": 0, "merge_conflicts": 1, "tasks_at_once": 2}},
	} {
		t.Run(tc.setup+"/"+tc.scenario, func(t *testing.T) {
			t.Parallel()
			name := tc.setup[:1] + strings.ReplaceAll(tc.scenario, " ", "")
			scenario, fakes, _ := strings.Cut(tc.scenario, " ") // what the stand-in does, after the scenario
			home, out := filepath.Join(tmp, name+"h"), filepath.Join(tmp, name)
			if err := os.Mkdir(home, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.scenario == "cancel" { // the stand-in is busy when it is cancelled
				if err := os.WriteFile(filepath.Join(home, "fake-slow"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for _, f := range strings.Fields(fakes) {
				if err := os.WriteFile(filepath.Join(home, "fake-"+f), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(py, "-I", "-B", "run.py", tc.setup, "fake", out, "--moons-bin", bin,
				"--moons-config", "baseline", "--scenario", scenario)
			cmd.Env = []string{"HOME=" + home, "PATH=" + fake + string(os.PathListSeparator) + os.Getenv("PATH"),
				"GOPATH=" + gopath, "GOMODCACHE=" + modcache, "GOTOOLCHAIN=" + os.Getenv("GOTOOLCHAIN"), "LANG=C"}
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, b)
			}
			b, err := os.ReadFile(filepath.Join(out, "record.json"))
			if err != nil {
				t.Fatal(err)
			}
			var r record
			if err := json.Unmarshal(b, &r); err != nil {
				t.Fatal(err)
			}
			tc.want["tool_exit_code"] = 0
			if tc.scenario != "cancel" { // half a fix isn't checked
				tc.want["verify_exit_code"] = 0
			}
			for k, want := range tc.want {
				if c, ok := r.Counter[k]; !ok || c.Value == nil || *c.Value != want || c.Source != "measured" {
					t.Errorf("%s = %+v, want %v", k, c, want)
				}
			}
			if c := r.Counter["processes_seen"]; tc.scenario == "cancel" && (c.Value == nil || *c.Value < 2) {
				t.Errorf("processes_seen = %+v: nothing was running when it was cancelled", c)
			}
			if c := r.Counter["review_lines"]; tc.setup == "team" && (c.Value == nil || *c.Value < 100) {
				t.Errorf("review_lines = %+v", c)
			}
			calls, _ := os.ReadFile(filepath.Join(home, "fake-claude.log"))
			if n := strings.Count(string(calls), "\n"); n != tc.calls {
				t.Errorf("the stand-in claude was called %d times, want %d", n, tc.calls)
			}
		})
	}
}

// cancel's check sees what a cancelled task leaves behind: a process it had
// seen, and one it hadn't whose command names the run's folder.
func TestRunnerSeesWhatIsLeftRunning(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	out, err := exec.Command(py, "-I", "-B", "-c", `import importlib.util, subprocess, sys
from pathlib import Path
spec = importlib.util.spec_from_file_location("run", "run.py")
run = importlib.util.module_from_spec(spec)
spec.loader.exec_module(run)
out = Path("/nowhere/benchmark-run")
code = "import time; time.sleep(60)"
seen = subprocess.Popen([sys.executable, "-c", code])
named = subprocess.Popen([sys.executable, "-c", code, str(out / "work" / "x")])
try:
    kids = run.children(run.os.getpid())
    print(seen.pid in kids and named.pid in kids)
    mine = {seen.pid: kids[seen.pid]}
    print(set(run.left_running(mine, out, 0.5)) == {seen.pid, named.pid})
finally:
    seen.kill(), named.kill(), seen.wait(), named.wait()
print(run.left_running(mine, out, 0.5) == {})`).CombinedOutput()
	if err != nil || string(out) != "True\nTrue\nTrue\n" {
		t.Errorf("%v\n%s", err, out)
	}
}
