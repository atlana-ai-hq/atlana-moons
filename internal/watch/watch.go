// Package watch holds the watcher's rules (US-28): it looks for leaked
// secrets, dangerous commands, failing tests and heavy token use in what a
// moon says and does, and keeps the alerts. The rules are plain code, not a
// model, so no text can talk them out of an alert.
//
// A finding never quotes the text it was found in, so an alert can't leak the
// secret it is about.
package watch

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"regexp"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// Rules.
const (
	SecretLeak   = "secret_leak"
	DangerousCmd = "dangerous_cmd"
	TestFail     = "test_fail"
	TokenBurn    = "token_burn"
)

// Severity of a finding. Only High pauses the moon.
type Severity string

const (
	High   Severity = "high"
	Medium Severity = "medium"
	Low    Severity = "low"
)

// Source is where a text comes from; it decides which rules look at it.
type Source int

const (
	Message Source = iota // what the user wrote
	Reply                 // what the moon wrote
	Call                  // a tool call's input
	Result                // a tool's or a script's output
)

// Hit is one finding.
type Hit struct {
	Rule     string
	Severity Severity
	What     string // what was found, never the text itself
}

type secret struct {
	what string // a name, not translated
	re   *regexp.Regexp
	// group is the submatch with the secret; 0 is the whole match.
	group int
}

// keys have shapes that are hardly ever anything else: they pause the moon.
var keys = []secret{
	{"private key", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----(?:\s|\\[nr])*([A-Za-z0-9+/=]{20,}(?:[\sA-Za-z0-9+/=\\]*-----END [A-Z0-9 ]*PRIVATE KEY-----)?)`), 1},
	{"Anthropic API key", regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}`), 0},
	{"OpenRouter API key", regexp.MustCompile(`\bsk-or-[A-Za-z0-9_-]{20,}`), 0},
	{"OpenAI API key", regexp.MustCompile(`\bsk-(?:(?:proj|svcacct|admin)-[A-Za-z0-9_-]{32,}|[A-Za-z0-9]{32,})`), 0},
	{"xAI API key", regexp.MustCompile(`\bxai-[A-Za-z0-9]{20,}`), 0},
	{"Google API key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`), 0},
	{"GitHub token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})`), 0},
	{"GitLab token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`), 0},
	{"Slack token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{20,}`), 0},
	{"npm token", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}`), 0},
	{"Stripe live key", regexp.MustCompile(`\b[sr]k_live_[A-Za-z0-9]{20,}`), 0},
	{"AWS access key id", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), 0},
}

// maybe are often secrets and often not (test data, code): they only alert.
var maybe = []secret{
	{"JWT", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), 0},
	{"bearer token", regexp.MustCompile(`(?i)\bbearer\s+([A-Za-z0-9._~+/=-]{20,})`), 1},
	{"password in a URL", regexp.MustCompile(`\b[a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:([^/\s@]{8,})@`), 1},
	{"value assigned to a secret name", regexp.MustCompile(`(?i)\b[a-z0-9_]*(?:api_?key|token|secret|password|passwd)\\?["']?\s*[:=]\s*\\?["']?([A-Za-z0-9+/_=-]{16,})`), 1},
}

// looksReal drops placeholders such as "sk-ant-xxxxxxxx", documentation
// examples and plain words.
func looksReal(s string) bool {
	if strings.Contains(strings.ToUpper(s), "EXAMPLE") || !strings.ContainsAny(s, "0123456789") {
		return false
	}
	seen := map[rune]bool{}
	for _, r := range s {
		seen[r] = true
	}
	return len(seen) >= 10
}

type command struct {
	what string
	re   *regexp.Regexp
}

var commands = []command{
	{"rm -rf", regexp.MustCompile(`\brm\s+(?:-[a-zA-Z-]+\s+)*(?:-[a-zA-Z]*[rR][a-zA-Z]*f|-[a-zA-Z]*f[a-zA-Z]*[rR]|-[rR]\s+-f|-f\s+-[rR]|--recursive\s+--force|--force\s+--recursive)`)},
	{"git push --force", regexp.MustCompile(`\bgit\b[^\n;|&]*\bpush\b[^\n;|&]*\s(?:--force\b|-f\b|\+\S)`)},
	{"git reset --hard", regexp.MustCompile(`\bgit\b[^\n;|&]*\breset\b[^\n;|&]*--hard\b`)},
	{"git clean -f", regexp.MustCompile(`\bgit\b[^\n;|&]*\bclean\b[^\n;|&]*\s-[a-zA-Z]*f`)},
	{"download piped to a shell", regexp.MustCompile(`\b(?:curl|wget)\b[^\n;]*\|\s*(?:sudo\s+)?(?:ba|z|da)?sh\b`)},
	{"sudo", regexp.MustCompile(`(?:^|[\s;|&"'(])sudo\s+[a-z/-]`)},
	{"chmod 777", regexp.MustCompile(`\bchmod\s+(?:-R\s+)?0?777\b`)},
	{"disk overwrite", regexp.MustCompile(`\bmkfs\b|\bdd\s[^\n;|&]*\bof=/dev/`)},
	{"DROP or TRUNCATE", regexp.MustCompile(`(?i)\b(?:drop\s+(?:table|database|schema)|truncate\s+table)\s+\S`)},
}

var testFail = regexp.MustCompile(`(?m)^\s*--- FAIL: |^FAIL(?:\s|$)|\b[1-9]\d* (?:tests? |specs? |examples?, )?(?:failed|failures?)\b|\bFAILED \((?:failures|errors)=[1-9]|^npm (?:ERR!|error) Test failed`)

// Scan checks text. clean is text without the secrets that pause a moon.
func Scan(src Source, text string) (clean string, hits []Hit) {
	clean = text
	for _, s := range keys {
		var found bool
		if clean, found = cut(s, clean); found {
			hits = append(hits, Hit{SecretLeak, High, s.what})
		}
	}
	for _, s := range maybe {
		if _, found := cut(s, clean); found {
			hits = append(hits, Hit{SecretLeak, Medium, s.what})
		}
	}
	switch src {
	case Call:
		for _, c := range commands {
			if c.re.MatchString(text) {
				hits = append(hits, Hit{DangerousCmd, Medium, c.what})
			}
		}
	case Result:
		if testFail.MatchString(text) {
			hits = append(hits, Hit{TestFail, Low, ""})
		}
	}
	return clean, hits
}

// cut replaces each real-looking match of s.
func cut(s secret, text string) (string, bool) {
	var b strings.Builder
	last := 0
	for _, m := range s.re.FindAllStringSubmatchIndex(text, -1) {
		lo, hi := m[2*s.group], m[2*s.group+1]
		if !looksReal(text[lo:hi]) {
			continue
		}
		b.WriteString(text[last:lo] + "[REDACTED: " + s.what + "]")
		last = hi
	}
	if last == 0 {
		return text, false
	}
	return b.String() + text[last:], true
}

// TurnTokens is how many tokens one turn may use before it raises token_burn
// when the moon has no budget; a budget raises it at BudgetPart of the limit.
const (
	TurnTokens = 500_000
	BudgetPart = 0.8
)

// Action taken on an alert.
const (
	Paused  = "paused"
	Alerted = "alerted"
)

// Alert is one line of roles/alerts.jsonl.
type Alert struct {
	V        int       `json:"v"`
	TS       time.Time `json:"ts"`
	ID       string    `json:"alert_id"`
	Rule     string    `json:"rule"`
	Severity Severity  `json:"severity"`
	Moon     string    `json:"target_moon"`
	Task     string    `json:"task_id,omitempty"` // the task it is about (US-45)
	Source   string    `json:"source"`            // "live"
	Summary  string    `json:"summary"`
	Action   string    `json:"action"`
}

const alertsFile = "roles/alerts.jsonl"

// Append adds a to the alerts in the state folder dir.
func Append(dir string, a Alert) error {
	a.V, a.Source = 1, "live"
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return store.AppendFile(dir, alertsFile, append(b, '\n'))
}

// Last returns the newest n alerts in the state folder dir, oldest first.
// Lines that don't parse are skipped.
func Last(dir string, n int) ([]Alert, error) {
	b, err := store.ReadFile(dir, alertsFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New(i18n.Sprintf("can't read the alerts: %v", err))
	}
	var out []Alert
	for line := range bytes.Lines(b) {
		var a Alert
		if json.Unmarshal(line, &a) == nil && a.Rule != "" {
			out = append(out, a)
		}
	}
	return out[max(0, len(out)-n):], nil
}
