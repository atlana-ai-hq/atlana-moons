package gitinspect

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// LogEntry is one commit. Its author and subject are untrusted text.
type LogEntry struct {
	Commit  string
	At      time.Time // when it was committed
	Author  string
	Subject string
}

// Log lists the newest commits of tip, at most limit; more says there are
// older ones. With a not, its commits and those before them are left out.
// Both are full SHAs. rev-list, unlike git log, reads no setting that could
// run a program to check a signature.
func (in *Inspector) Log(ctx context.Context, tip, not string, limit int) (list []LogEntry, more bool, err error) {
	if !isSHA(tip) || not != "" && !isSHA(not) || limit < 1 {
		return nil, false, &Error{CodeUnknownRef, i18n.T("a list of commits needs full commit ids")}
	}
	args := []string{"rev-list", "--max-count=" + strconv.Itoa(limit+1), "--no-commit-header", "--encoding=UTF-8",
		"--format=%H%x00%ct%x00%an%x00%s%x00", tip}
	if not != "" {
		args = append(args, "^"+not)
	}
	out, err := in.git(ctx, maxList, append(args, "--")...)
	if err != nil {
		return nil, false, err
	}
	tok := strings.Split(string(out), "\x00")
	for ; len(tok) > 4; tok = tok[4:] {
		sha := strings.TrimPrefix(tok[0], "\n") // git ends each one with a line break
		sec, err := strconv.ParseInt(tok[1], 10, 64)
		if err != nil || !isSHA(sha) {
			return nil, false, &Error{CodeInspectError, i18n.T("git rev-list printed something unexpected")}
		}
		list = append(list, LogEntry{Commit: sha, At: time.Unix(sec, 0), Author: tok[2], Subject: tok[3]})
	}
	if strings.TrimSpace(strings.Join(tok, "")) != "" {
		return nil, false, &Error{CodeInspectError, i18n.T("git rev-list printed something unexpected")}
	}
	if len(list) > limit {
		return list[:limit], true, nil
	}
	return list, false, nil
}

// TaskBranches are the local branches below moons/, by name, with the commit
// each one is at.
func (in *Inspector) TaskBranches(ctx context.Context) (map[string]string, error) {
	out, err := in.git(ctx, maxList, "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads/moons/")
	if err != nil {
		return nil, err
	}
	all := map[string]string{}
	for l := range strings.Lines(string(out)) {
		sha, ref, ok := strings.Cut(strings.TrimSuffix(l, "\n"), " ")
		if name, local := strings.CutPrefix(ref, "refs/heads/"); ok && local && isSHA(sha) {
			all[name] = sha
		}
	}
	return all, nil
}
