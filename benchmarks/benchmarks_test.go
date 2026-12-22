//go:build unix

// Package benchmarks checks the benchmark's own files; it calls no model.
package benchmarks

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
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
	V       int      `json:"v"`
	Fixture string   `json:"fixture_digest"`
	Records []record `json:"records"`
}

// fixtureDigest covers everything a run depends on.
func fixtureDigest(t *testing.T) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir("recoverability", func(p string, d fs.DirEntry, err error) error { // in name order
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
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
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
	if got := fixtureDigest(t); bl.Fixture != got {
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
