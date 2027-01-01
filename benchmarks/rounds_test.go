//go:build unix

package benchmarks

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeRunner stands in for run.py: each run costs a dollar, and the time
// grows by the setup, so the ranges are known.
const fakeRunner = `import json, sys
from pathlib import Path
setup, out, scenario = sys.argv[1], Path(sys.argv[3]), sys.argv[sys.argv.index("--scenario") + 1]
out.mkdir(parents=True)
if (out.parent / "break").exists():
    sys.exit(3)
n = int(out.name[-1])
c = lambda v, s="measured": {"value": v, "source": s if v is not None else "unavailable"}
wall = {"claude": 10000, "moons": 10500, "team": 90000}[setup] + 1000 * n
fails = setup == "moons" and scenario == "feature" and n == 2
(out / "record.json").write_text(json.dumps({"setup": setup, "scenario": scenario, "status": "captured", "counters": {
    "wall_ms": c(wall), "input_tokens": c(5000, "reported"), "cached_input_tokens": c(4000, "reported"), "output_tokens": c(100, "reported"),
    "reported_cost_usd": c(1.0, "reported"), "approvals": c(0 if setup == "claude" else 5), "review_lines": c(40), "review_test_lines": c(20),
    "processes_seen": c(3), "processes_left": c(0), "main_changes": c(0), "cancel_ms": c(900),
    "tasks_at_once": c(2 if "new" in sys.argv[sys.argv.index("--moons-bin") + 1:][0].rsplit("/", 1)[-1] else 1) if "--moons-bin" in sys.argv else c(None), "steps_asked": c(2),
    "tool_exit_code": c(0), "verify_exit_code": c(None if scenario == "cancel" else int(fails))}}))
`

func TestRounds(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	tmp := t.TempDir()
	runner := filepath.Join(tmp, "fake.py")
	if err := os.WriteFile(runner, []byte(fakeRunner), 0o600); err != nil {
		t.Fatal(err)
	}
	rounds := func(args ...string) (string, error) {
		out, err := exec.Command(py, append([]string{"-I", "-B", "rounds.py"}, args...)...).CombinedOutput()
		return string(out), err
	}
	base := filepath.Join(tmp, "runs")
	run := func(cost, n string) (string, error) {
		return rounds("run", base, "--model", "fake", "--moons-bin", "moons", "--runner", runner, "--max-cost", cost, "--rounds", n)
	}
	count := func() int {
		m, _ := filepath.Glob(filepath.Join(base, "*", "record.json"))
		return len(m)
	}

	if out, err := run("100", "1"); err != nil || count() != 8 {
		t.Fatalf("%d runs: %v\n%s", count(), err, out)
	}
	// The cap counts what the first round spent, and nothing runs twice.
	if out, err := run("10", "3"); err == nil || !strings.Contains(out, "cost cap") || count() != 10 {
		t.Errorf("%d runs at a cap of 10: %v\n%s", count(), err, out)
	}
	// A run without a record stops the rest, also the next time.
	if err := os.WriteFile(filepath.Join(base, "break"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run("100", "3"); err == nil || !strings.Contains(out, "no record") {
		t.Errorf("a broken run went on: %v\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(base, "break")); err != nil {
		t.Fatal(err)
	}
	out, err := run("100", "3")
	if err == nil || !strings.Contains(out, "isn't known") || count() != 10 {
		t.Fatalf("a run without a record was passed over: %v\n%s", err, out)
	}
	broken, _, _ := strings.Cut(out, " has no record")
	if !strings.Contains(broken, tmp[strings.LastIndex(tmp, "TestRounds"):]) {
		t.Fatalf("%q", broken)
	}
	if err := os.Remove(strings.TrimSpace(broken)); err != nil {
		t.Fatal(err)
	}
	if out, err := run("100", "3"); err != nil || count() != 24 {
		t.Fatalf("%d runs: %v\n%s", count(), err, out)
	}

	out, err = rounds("results", base, "--commit", "abc", "--write", filepath.Join(tmp, "res"))
	if err != nil {
		t.Fatal(out)
	}
	for _, want := range []string{
		"| Time | 12 s (11 s to 13 s) | 12 s (12 s to 14 s): no clear difference | 92 s (91 s to 93 s): more |", // they overlap; the team's don't
		"| Runs that passed | 3 of 3 | 2 of 3 |",
		"| Questions for the person | 0 (0 to 0) | 5 (5 to 5): more |",
		"| Tokens not from the cache | 1k (1k to 1k) | 1k (1k to 1k): no clear difference |",
		"Failed runs: one moon, feature, round 2.",
		"| 3 | yes | 3 | 0 | 0 | 0.9 s |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	// The files it writes are what results/ takes, digest included.
	for _, scenario := range []string{"mixed", "feature", "parts", "cancel"} {
		checkResults(t, filepath.Join(tmp, "res-"+scenario+".json"))
	}
	var parts baseline
	b, err := os.ReadFile(filepath.Join(tmp, "res-parts.json"))
	if err != nil || json.Unmarshal(b, &parts) != nil || len(parts.Records) != 9 {
		t.Errorf("%d records of parts (%v)", len(parts.Records), err)
	}
}

// The steps comparison: the team before the change runs the older moons, and
// the team with the new instructions is what the others are compared with.
func TestRoundsOfSteps(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	tmp := t.TempDir()
	runner := filepath.Join(tmp, "fake.py")
	if err := os.WriteFile(runner, []byte(fakeRunner), 0o600); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(tmp, "runs")
	rounds := func(args ...string) (string, error) {
		out, err := exec.Command(py, append([]string{"-I", "-B", "rounds.py"}, args...)...).CombinedOutput()
		return string(out), err
	}
	run := []string{"run", base, "--set", "steps", "--model", "fake", "--moons-bin", "new", "--runner", runner, "--max-cost", "100"}
	if out, err := rounds(run...); err == nil || !strings.Contains(out, "--before-bin") {
		t.Errorf("ran without the older moons: %v\n%s", err, out)
	}
	if out, err := rounds(append(run, "--before-bin", "old")...); err != nil || !strings.Contains(out, "12 runs, $12.00") {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := rounds("results", base, "--set", "steps", "--commit", "abc", "--before-commit", "def", "--write", filepath.Join(tmp, "res"))
	if err != nil {
		t.Fatal(out)
	}
	for _, want := range []string{
		"| | the team, new instructions | the team before | one moon |",
		"| Runs with two tasks at once | 3 of 3 | 0 of 3 | - |",
		"| Time | 92 s (91 s to 93 s) | 92 s (91 s to 93 s): no clear difference | 12 s (12 s to 14 s): less |",
		"### A part that needs the other",
		"Failed runs: none.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	b, err := os.ReadFile(filepath.Join(tmp, "res-parts.json"))
	if err != nil || strings.Count(string(b), `"arm": "before"`) != 3 || !strings.Contains(string(b), `"before_commit": "def"`) {
		t.Errorf("%v\n%s", err, b)
	}
	for _, scenario := range []string{"parts", "chain"} {
		checkResults(t, filepath.Join(tmp, "res-"+scenario+".json"))
	}
}
