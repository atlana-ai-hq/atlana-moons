package scripts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"sync"
	"unicode"
)

// Request asks the user whether a script may run.
type Request struct {
	Moon    string
	Script  Script
	Hash    string
	Changed bool // a different hash was approved before
}

// Approver decides whether a new or changed script may run. It may block
// (the TUI waits for the user); it should return when ctx is done.
type Approver func(ctx context.Context, req Request) (bool, error)

// Approvals stores approved hashes per moon (*store.Store implements it).
type Approvals interface {
	LoadApprovals(moon string) (map[string]string, error)
	SaveApprovals(moon string, approved map[string]string) error
}

// Ran is one script considered for a turn.
type Ran struct {
	Script   Script
	Result   Result
	Declined bool   // the user didn't approve it; it didn't run
	Note     string // why it didn't run, if it didn't
}

// Gate runs a moon's declared scripts for a turn, asking for approval when a
// script is new or changed. It only ever runs scripts from Scripts.
type Gate struct {
	Moon      string
	Scripts   []Script
	Runner    Runner
	Approvals Approvals
	Approve   Approver // nil declines every unapproved script

	mu sync.Mutex
}

// stopwords are left out when `when` is matched against the input.
var stopwords = map[string]bool{
	"about": true, "after": true, "always": true, "asking": true, "before": true,
	"each": true, "every": true, "from": true, "into": true, "model": true,
	"that": true, "the": true, "them": true, "then": true, "this": true,
	"turn": true, "when": true, "with": true, "user": true, "asks": true,
}

// Keywords returns the words of a `when` that select a script: words of
// four or more letters that aren't stopwords.
func Keywords(when string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(when), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_'
	}) {
		if len([]rune(w)) >= 4 && !stopwords[w] {
			out = append(out, w)
		}
	}
	return out
}

// Matches decides whether s runs for this input. The rule is simple on
// purpose: a script with no `when` (or no keywords in it) runs on every
// turn; otherwise it runs when the input names the script or contains one of
// the `when` keywords (case-insensitive).
func Matches(s Script, input string) bool {
	kw := Keywords(s.When)
	if len(kw) == 0 {
		return true
	}
	in := strings.ToLower(input)
	if s.Name != "" && strings.Contains(in, strings.ToLower(s.Name)) {
		return true
	}
	for _, k := range kw {
		if strings.Contains(in, k) {
			return true
		}
	}
	return false
}

// Hash identifies a script's definition and, when its program is a file,
// the file's content. Any change asks for approval again.
func (g *Gate) Hash(s Script) string {
	h := sha256.New()
	fmt.Fprintf(h, "name=%s\x00run=%s\x00", s.Name, s.Run)
	if prog, _, err := g.Runner.Command(s.Run); err == nil && !isShell(s.Run) {
		if b, err := os.ReadFile(prog); err == nil {
			h.Write(b)
		}
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// Run runs every declared script that matches input, in declaration order.
func (g *Gate) Run(ctx context.Context, input string) []Ran {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []Ran
	for _, s := range g.Scripts {
		if !Matches(s, input) {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		ok, note := g.approved(ctx, s)
		if !ok {
			out = append(out, Ran{Script: s, Declined: true, Note: note})
			continue
		}
		out = append(out, Ran{Script: s, Result: g.Runner.Run(ctx, s)})
	}
	return out
}

func (g *Gate) approved(ctx context.Context, s Script) (bool, string) {
	hash := g.Hash(s)
	var known map[string]string
	if g.Approvals != nil {
		m, err := g.Approvals.LoadApprovals(g.Moon)
		if err != nil {
			return false, "can't read approvals: " + err.Error()
		}
		known = m
	}
	if known == nil {
		known = map[string]string{}
	}
	prev, seen := known[s.Name]
	if prev == hash {
		return true, ""
	}
	if g.Approve == nil {
		return false, "not approved"
	}
	ok, err := g.Approve(ctx, Request{Moon: g.Moon, Script: s, Hash: hash, Changed: seen})
	if err != nil {
		return false, "approval failed: " + err.Error()
	}
	if !ok {
		return false, "declined by the user"
	}
	known[s.Name] = hash
	if g.Approvals != nil {
		if err := g.Approvals.SaveApprovals(g.Moon, known); err != nil {
			return true, "approved, but the approval couldn't be saved: " + err.Error()
		}
	}
	return true, ""
}

// Block renders what the model gets from the scripts: only their trimmed
// output, the exit code and, on failure, the stderr tail. It is "" when no
// script was considered.
func Block(rans []Ran) string {
	if len(rans) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Script output (run by the app before this message)\n")
	for _, r := range rans {
		switch {
		case r.Declined:
			fmt.Fprintf(&b, "\n### %s: not run (%s)\n", r.Script.Name, r.Note)
			continue
		case r.Result.TimedOut:
			fmt.Fprintf(&b, "\n### %s: script_timeout after %ds\n", r.Script.Name, r.Script.TimeoutS)
		case r.Result.ExitCode != 0:
			fmt.Fprintf(&b, "\n### %s: script_failed, exit %d\n", r.Script.Name, r.Result.ExitCode)
		default:
			fmt.Fprintf(&b, "\n### %s: exit 0\n", r.Script.Name)
		}
		if out := strings.TrimRight(r.Result.Stdout, "\n"); out != "" {
			fmt.Fprintf(&b, "```\n%s\n```\n", out)
		}
		if r.Result.Failed() {
			if tail := strings.TrimRight(r.Result.StderrTail, "\n"); tail != "" {
				fmt.Fprintf(&b, "stderr (tail):\n```\n%s\n```\n", tail)
			}
		}
	}
	return b.String()
}
