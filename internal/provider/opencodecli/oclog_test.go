package opencodecli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Shaped like opencode's log; the org id is fake.
const sampleLog = `timestamp=2026-12-05T22:04:18.397Z level=WARN run=a message="duplicate skill name" name=xlsx
timestamp=2026-12-05T22:04:18.834Z level=ERROR run=a message="stream error" providerID=opencode modelID=old-model small=false agent=build error.error="AI_APICallError: before the run"
timestamp=2026-12-05T22:05:16.733Z level=ERROR run=b message="stream error" providerID=opencode modelID=gpt-5.4-nano small=true agent=title error.error="AI_APICallError: Your balance is empty. Add balance at https://opencode.ai/console/org_FAKE123/billing?credits=1, or switch to a free model."
timestamp=2026-12-05T22:05:17.674Z level=ERROR run=b message="stream error" providerID=opencode modelID=deepseek-v4.1-flash-free small=false agent=build error.error="AI_APICallError: Free usage limit reached. Subscribe to keep going: https://opencode.ai/go"
`

func writeLog(t *testing.T, s string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "opencode.log")
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func at(s string) time.Time {
	ts, _ := time.Parse(time.RFC3339, s)
	return ts
}

func TestDiagnosePrefersTheMainModel(t *testing.T) {
	e := diagnose(writeLog(t, sampleLog), at("2026-12-05T22:05:00Z"))
	if e == nil {
		t.Fatal("no error found")
	}
	if e.Code != provider.CodeQuotaExceeded || !strings.Contains(e.Message, "deepseek-v4.1-flash-free") || !strings.Contains(e.Message, "Free usage limit reached") {
		t.Fatalf("got %+v", e)
	}
	if strings.Contains(e.Message, "AI_APICallError") || strings.Contains(e.Message, "/go") {
		t.Errorf("not cleaned: %q", e.Message)
	}
}

func TestDiagnoseTitleOnlyAndHidesAccountIDs(t *testing.T) {
	lines := strings.Split(sampleLog, "\n")
	e := diagnose(writeLog(t, strings.Join(lines[:3], "\n")), at("2026-12-05T22:05:00Z"))
	if e == nil || !strings.Contains(e.Message, "balance is empty") {
		t.Fatalf("got %+v", e)
	}
	if strings.Contains(e.Message, "org_FAKE123") || strings.Contains(e.Message, "credits=") {
		t.Errorf("account id leaked: %q", e.Message)
	}
}

func TestDiagnoseIgnoresOlderErrorsAndMissingLog(t *testing.T) {
	if e := diagnose(writeLog(t, sampleLog), at("2026-12-05T23:00:00Z")); e != nil {
		t.Errorf("old error counted: %+v", e)
	}
	if e := diagnose(filepath.Join(t.TempDir(), "none.log"), time.Time{}); e != nil {
		t.Errorf("missing log: %+v", e)
	}
	if e := diagnose("", time.Time{}); e != nil {
		t.Errorf("no path: %+v", e)
	}
}

func TestLogPath(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if got := LogPath(env(map[string]string{"HOME": "/h"})); got != "/h/.local/share/opencode/log/opencode.log" {
		t.Errorf("HOME: %s", got)
	}
	if got := LogPath(env(map[string]string{"HOME": "/h", "XDG_DATA_HOME": "/x"})); got != "/x/opencode/log/opencode.log" {
		t.Errorf("XDG: %s", got)
	}
	if LogPath(nil) != "" || LogPath(env(nil)) != "" {
		t.Error("no env must mean no log")
	}
}
