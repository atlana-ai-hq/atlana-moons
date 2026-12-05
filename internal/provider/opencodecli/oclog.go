package opencodecli

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// LogPath is where opencode writes its log: $XDG_DATA_HOME/opencode/log, or
// ~/.local/share/opencode/log. getenv nil (tests) means no log.
func LogPath(getenv func(string) string) string {
	if getenv == nil {
		return ""
	}
	base := getenv("XDG_DATA_HOME")
	if base == "" {
		home := getenv("HOME")
		if home == "" {
			return ""
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "opencode", "log", "opencode.log")
}

// logTail is how much of the end of the log is read on each check.
const logTail = 64 * 1024

var (
	logTime  = regexp.MustCompile(`^timestamp=(\S+)`)
	logModel = regexp.MustCompile(` modelID=(\S+)`)
	logErr   = regexp.MustCompile(` error\.error="((?:[^"\\]|\\.)*)"`)
	logURL   = regexp.MustCompile(`https?://[^\s"')]+`)
)

// diagnose reads the end of opencode's log for a provider error logged
// since the run started: opencode keeps retrying it without printing
// anything, so the log is the only place that says why. The title model's
// errors (small=true) only count when the main model logged none.
func diagnose(path string, since time.Time) *provider.Error {
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > logTail {
		_, _ = f.Seek(st.Size()-logTail, io.SeekStart)
	}
	data, _ := io.ReadAll(io.LimitReader(f, logTail))
	var main, title *provider.Error
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), logTail)
	for sc.Scan() {
		line := sc.Text()
		if !strings.Contains(line, "level=ERROR") || !strings.Contains(line, `message="stream error"`) {
			continue
		}
		m := logTime.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ts, err := time.Parse(time.RFC3339Nano, m[1])
		if err != nil || ts.Before(since) {
			continue
		}
		e := logErr.FindStringSubmatch(line)
		if e == nil {
			continue
		}
		msg := clean(e[1])
		model := ""
		if mm := logModel.FindStringSubmatch(line); mm != nil {
			model = mm[1]
		}
		perr := &provider.Error{Code: logCode(msg), Message: i18n.Sprintf("opencode can't use %s: %s", model, msg)}
		if strings.Contains(line, " small=true") {
			title = perr
		} else {
			main = perr
		}
	}
	if main != nil {
		return main
	}
	return title
}

// clean shortens a logged error for the chat. URLs keep only their host:
// opencode's billing links carry the account's organization id.
func clean(s string) string {
	s = strings.ReplaceAll(s, `\"`, `"`)
	s = strings.TrimPrefix(s, "AI_APICallError: ")
	s = logURL.ReplaceAllStringFunc(s, func(u string) string {
		rest := u[strings.Index(u, "//")+2:]
		if i := strings.IndexAny(rest, "/?#"); i >= 0 {
			rest = rest[:i]
		}
		return rest
	})
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return strings.TrimSpace(s)
}

func logCode(msg string) provider.Code {
	m := strings.ToLower(msg)
	switch {
	case strings.Contains(m, "balance") || strings.Contains(m, "credit") || strings.Contains(m, "usage limit") || strings.Contains(m, "quota") || strings.Contains(m, "insufficient"):
		return provider.CodeQuotaExceeded
	case strings.Contains(m, "rate limit") || strings.Contains(m, "429"):
		return provider.CodeRateLimited
	case strings.Contains(m, "api key") || strings.Contains(m, "unauthorized"):
		return provider.CodeNotLoggedIn
	}
	return provider.CodeUnavailable
}
