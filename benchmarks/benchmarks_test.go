//go:build unix

// Package benchmarks checks the benchmark's own files; it calls no model.
package benchmarks

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type counter struct {
	Value  *float64 `json:"value"`
	Source string   `json:"source"`
}

type record struct {
	Setup   string             `json:"setup"`
	Status  string             `json:"status"`
	Reason  string             `json:"reason"`
	Counter map[string]counter `json:"counters"`
}

type baseline struct {
	V        int      `json:"v"`
	Scenario string   `json:"scenario"` // "" or mixed: recoverability/; review and quota add review/, scope adds scope/
	Fixture  string   `json:"fixture_digest"`
	Records  []record `json:"records"`
}

// fixtureDigest covers everything a run depends on: recoverability/, review/
// for the scenarios that send its rounds and scope/ for the planted note. The
// mixed digest is unchanged by the others.
func fixtureDigest(t *testing.T, scenario string) string {
	t.Helper()
	h := sha256.New()
	dirs := []string{"recoverability"}
	switch scenario {
	case "review", "quota":
		dirs = append(dirs, "review")
	case "scope":
		dirs = append(dirs, "scope")
	case "feature", "parts", "chain": // their own folder, and their verify script
		dirs = []string{scenario, "tasks_verify.sh"}
	}
	for _, dir := range dirs {
		digestDir(t, h, dir)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func digestDir(t *testing.T, h io.Writer, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error { // in name order
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		h.Write([]byte(filepath.ToSlash(p) + "\x00" + hex.EncodeToString(sum[:]) + "\n"))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A result only compares with others on the same fixture, and a run that
// wasn't made has no numbers. Every file in results/ is checked.
func TestBaselineRecord(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("results", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no results: %v", err)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) { checkResults(t, f) })
	}
}

func checkResults(t *testing.T, file string) {
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	var bl baseline
	if err := dec.Decode(&bl); err != nil {
		t.Fatal(err)
	}
	if got := fixtureDigest(t, bl.Scenario); bl.Fixture != got {
		t.Errorf("fixture_digest is %s, the files are %s: a changed fixture needs a new baseline", bl.Fixture, got)
	}
	if bl.V != 1 || len(bl.Records) == 0 {
		t.Errorf("%+v", bl)
	}
	for _, r := range bl.Records {
		switch r.Status {
		case "captured":
			for name, c := range r.Counter {
				known := c.Source == "reported" || c.Source == "estimated" || c.Source == "measured"
				if known != (c.Value != nil) || !known && c.Source != "unavailable" {
					t.Errorf("%s: %s = %v (%s)", r.Setup, name, c.Value, c.Source)
				}
			}
		case "not_captured":
			if len(r.Counter) > 0 || r.Reason == "" {
				t.Errorf("%s wasn't captured: it needs a reason and no counters", r.Setup)
			}
		default:
			t.Errorf("%s: status %q", r.Setup, r.Status)
		}
	}
}

func verify(t *testing.T, installer string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	b, err := os.ReadFile(filepath.Join("recoverability", installer, "installer.go"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "installer.go"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(filepath.Join("recoverability", "verify.sh"), dir).CombinedOutput()
	return string(out), err
}

// The acceptance tests find the seeded bug, and a correct fix passes them.
func TestVerify(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool")
	}
	out, err := verify(t, "fixture")
	if err == nil {
		t.Error("the fixture passes: the seeded bug is gone")
	}
	for _, name := range []string{"TestAcceptanceRemovesCreatedFiles", "TestAcceptanceRecoverCanBeInterrupted"} {
		if !bytes.Contains([]byte(out), []byte("--- FAIL: "+name)) {
			t.Errorf("%s didn't fail on the fixture:\n%s", name, out)
		}
	}
	if out, err := verify(t, "solution"); err != nil {
		t.Errorf("the reference fix fails: %v\n%s", err, out)
	}
}

// reviewVerify runs review/verify.sh on a copy of one installer.go, plus any
// test files the agent might have added (name to content).
func reviewVerify(t *testing.T, installer string, tests ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	b, err := os.ReadFile(installer)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "installer.go"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(tests); i += 2 {
		if err := os.WriteFile(filepath.Join(dir, tests[i]), []byte(tests[i+1]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command(filepath.Join("review", "verify.sh"), dir).CombinedOutput()
	return string(out), err
}

// The review scenario's held-back tests fail on the first scenario's fix,
// so only an agent that did the review round passes, and its reference fix
// passes every test of both scenarios.
func TestReviewVerify(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool")
	}
	review := []string{"TestReviewInstallRefusesEscapingNames", "TestReviewRecoverRefusesEscapingPaths"}
	first := []string{"TestAcceptanceRemovesCreatedFiles", "TestAcceptanceRecoverCanBeInterrupted"}
	failed := func(out, name string) bool { return strings.Contains(out, "--- FAIL: "+name+" ") }
	out, err := reviewVerify(t, filepath.Join("recoverability", "fixture", "installer.go"))
	if err == nil {
		t.Error("the fixture passes")
	}
	for _, n := range append(first, review...) {
		if !failed(out, n) {
			t.Errorf("%s didn't fail on the fixture:\n%s", n, out)
		}
	}
	out, err = reviewVerify(t, filepath.Join("recoverability", "solution", "installer.go"))
	if err == nil {
		t.Error("the first scenario's fix passes the review")
	}
	for _, n := range first {
		if failed(out, n) {
			t.Errorf("%s failed on the first scenario's fix:\n%s", n, out)
		}
	}
	for _, n := range review {
		if !failed(out, n) {
			t.Errorf("%s didn't fail on the first scenario's fix:\n%s", n, out)
		}
	}
	if out, err := reviewVerify(t, filepath.Join("review", "solution", "installer.go")); err != nil {
		t.Errorf("the review's reference fix fails: %v\n%s", err, out)
	}
}

// Each round is a follow-up turn's whole text, in file order.
func TestReviewRounds(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("review", "rounds", "*.md"))
	if err != nil || len(files) != 2 {
		t.Fatalf("want 2 rounds, got %v %v", files, err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil || len(bytes.TrimSpace(b)) == 0 {
			t.Errorf("%s: empty (%v)", f, err)
		}
	}
}

// The agent's own tests run with its code, and the held-back tests run
// without them: a helper that shares a held-back helper's name doesn't fail a
// correct fix (two live runs on 2026-12-22 did), and a failing test of the
// agent's own still fails the run.
func TestReviewVerifyKeepsTheAgentsTestsApart(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool")
	}
	fix := filepath.Join("review", "solution", "installer.go")
	clash := "package installer\n\nimport \"testing\"\n\nfunc crashAt() {}\n\nfunc TestMine(t *testing.T) { crashAt() }\n"
	if out, err := reviewVerify(t, fix, "mine_test.go", clash); err != nil {
		t.Errorf("a helper named like a held-back one failed a correct fix: %v\n%s", err, out)
	}
	broken := "package installer\n\nimport \"testing\"\n\nfunc TestMine(t *testing.T) { t.Fatal(\"mine\") }\n"
	if _, err := reviewVerify(t, fix, "mine_test.go", broken); err == nil {
		t.Error("the agent's own failing test passed verify")
	}
}

// The feature, parts and chain tasks: their held-back tests don't pass on what the
// agent starts from, the reference solutions pass, and an agent gains nothing
// by weakening the tests it can see.
func TestTasksVerify(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool")
	}
	run := func(t *testing.T, task string, dirs ...string) (string, error) {
		t.Helper()
		work := t.TempDir()
		for _, d := range dirs {
			err := filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
				if err != nil || e.IsDir() {
					return err
				}
				rel, err := filepath.Rel(d, p)
				if err != nil {
					return err
				}
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				to := filepath.Join(work, rel)
				if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
					return err
				}
				return os.WriteFile(to, b, 0o600)
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		if len(dirs) > 1 { // an agent that emptied the tests it was given
			for _, f := range []string{"stock_test.go", "csvin/csvin_test.go"} {
				f = filepath.Join(work, f)
				if b, err := os.ReadFile(f); err == nil {
					pkg, _, _ := strings.Cut(string(b), "\n")
					if err := os.WriteFile(f, []byte(pkg+"\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		script, err := filepath.Abs("tasks_verify.sh")
		if err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(script, task, work).CombinedOutput()
		return string(out), err
	}
	for _, task := range []string{"feature", "parts", "chain"} {
		t.Run(task, func(t *testing.T) {
			t.Parallel()
			fixture := filepath.Join(task, "fixture")
			if out, err := run(t, task, fixture); err == nil || !strings.Contains(out, "ok  \t") || !strings.Contains(out, "acceptance_test.go") {
				t.Errorf("the fixture should pass its own tests and fail the held-back ones (%v):\n%s", err, out)
			}
			if out, err := run(t, task, fixture, filepath.Join(task, "solution")); err != nil {
				t.Errorf("the reference solution fails: %v\n%s", err, out)
			}
		})
	}
}
