package budget

// Deterministic-first US-4: the project's budget. Every model call the app
// makes goes through a Guard, which checks the Ledger before the call and
// charges it after. A cap refuses the next call; it can't stop one already
// running, so a call may end past a cap, and what it used is counted.

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// DefaultTrips is how many calls in a row may end rate limited before the
// breaker opens, when moons.yaml sets none.
const DefaultTrips = 2

// Limits come from moons.yaml `budget:`; 0 means none.
type Limits struct {
	MaxTokens, MaxCalls, Trips int
}

// State is budget.json: what the project's calls used since Since, and
// what a person set.
type State struct {
	V int `json:"v"`
	// Tokens counts every call's tokens; Estimated is the part that were
	// guesses (the provider reported none, or the call was cut short).
	Tokens    int       `json:"tokens"`
	Estimated int       `json:"estimated_tokens,omitempty"`
	Calls     int       `json:"calls"`
	Since     time.Time `json:"since"`
	// MaxTokens and MaxCalls, when set, are a person's raise; they replace
	// moons.yaml's until a reset.
	MaxTokens int `json:"max_tokens,omitempty"`
	MaxCalls  int `json:"max_calls,omitempty"`
	// RateLimited counts the calls in a row that ended rate limited.
	RateLimited int       `json:"rate_limited,omitempty"`
	Open        bool      `json:"open,omitempty"`
	OpenedAt    time.Time `json:"opened_at,omitzero"`
	Reason      string    `json:"reason,omitempty"`
}

// Status is the ledger as a person sees it.
type Status struct {
	State
	Caps       Limits // as they apply now: a person's raise, else moons.yaml
	Running    int    // calls under way
	Unreadable string // budget.json couldn't be read; no call is made
}

// Ledger is the project's budget, kept in budget.json.
type Ledger struct {
	mu      sync.Mutex
	path    string
	lim     Limits
	st      State
	running int // calls under way
	held    int // their input estimates, held against MaxTokens
	bad     string
	now     func() time.Time
}

// Open reads dir/budget.json. A file it can't read stops every call until
// a person resets it: the counts are never silently dropped.
func Open(dir string, lim Limits, now func() time.Time) *Ledger {
	if now == nil {
		now = time.Now
	}
	if lim.Trips <= 0 {
		lim.Trips = DefaultTrips
	}
	l := &Ledger{path: filepath.Join(dir, "budget.json"), lim: lim, now: now}
	b, err := os.ReadFile(l.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		l.st = State{V: 1, Since: now().UTC()}
	case err != nil:
		l.bad = err.Error()
	default:
		if err := json.Unmarshal(b, &l.st); err != nil || l.st.V != 1 {
			l.bad = i18n.T("budget.json isn't a budget file")
		}
	}
	return l
}

// limits are the caps in force.
func (l *Ledger) limitsLocked() Limits {
	lim := l.lim
	if l.st.MaxTokens > 0 {
		lim.MaxTokens = l.st.MaxTokens
	}
	if l.st.MaxCalls > 0 {
		lim.MaxCalls = l.st.MaxCalls
	}
	return lim
}

// refuseLocked says why a call that needs est more tokens can't start.
func (l *Ledger) refuseLocked(est int, newCall bool) error {
	lim := l.limitsLocked()
	switch {
	case l.bad != "":
		return &provider.Error{Code: provider.CodeBudgetExceeded, Message: i18n.Sprintf("the project's budget can't be read (%s); a person resets it with /budget project reset", l.bad)}
	case l.st.Open:
		return &provider.Error{Code: provider.CodeCircuitOpen, Message: i18n.Sprintf("no model calls: %s; a person resumes with /budget project resume", l.st.Reason)}
	case newCall && lim.MaxCalls > 0 && l.st.Calls+l.running >= lim.MaxCalls:
		return &provider.Error{Code: provider.CodeBudgetExceeded, Message: i18n.Sprintf("the project made %d of its %d model calls; a person raises it with /budget project raise", l.st.Calls, lim.MaxCalls)}
	case lim.MaxTokens > 0 && l.st.Tokens+l.held+est > lim.MaxTokens:
		return &provider.Error{Code: provider.CodeBudgetExceeded, Message: i18n.Sprintf("the project used %d of its %d tokens; a person raises it with /budget project raise", l.st.Tokens, lim.MaxTokens)}
	}
	return nil
}

// Check is whether more may be spent now, without starting a call: it is
// asked before a backup model is tried within a call.
func (l *Ledger) Check() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.refuseLocked(0, false)
}

// Call is a call under way.
type Call struct {
	l    *Ledger
	est  int
	once sync.Once
}

// Begin starts a call whose input is about est tokens, or refuses it. The
// call counts at once, so calls started together can't pass MaxCalls.
func (l *Ledger) Begin(est int) (*Call, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.refuseLocked(est, true); err != nil {
		return nil, err
	}
	l.running++
	l.held += est
	return &Call{l: l, est: est}, nil
}

// End charges what the call used. rateLimited opens the breaker after
// Trips calls in a row; any other end closes the count.
func (c *Call) End(u provider.Usage, rateLimited bool) {
	c.once.Do(func() {
		l := c.l
		l.mu.Lock()
		defer l.mu.Unlock()
		l.running--
		l.held -= c.est
		n := u.In + u.Out
		l.st.Tokens += n
		if u.Estimated {
			l.st.Estimated += n
		}
		l.st.Calls++
		if rateLimited {
			l.st.RateLimited++
			if l.st.RateLimited >= l.lim.Trips && !l.st.Open {
				l.st.Open, l.st.OpenedAt = true, l.now().UTC()
				l.st.Reason = i18n.Sprintf("%d calls in a row were rate limited", l.st.RateLimited)
			}
		} else {
			l.st.RateLimited = 0
		}
		l.saveLocked()
	})
}

// Status is the ledger now.
func (l *Ledger) Status() Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Status{State: l.st, Caps: l.limitsLocked(), Running: l.running, Unreadable: l.bad}
}

// Raise sets the project's caps, for a person: tokens and calls replace
// the ones in force; 0 keeps one.
func (l *Ledger) Raise(tokens, calls int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.bad != "" {
		return errors.New(i18n.T("the project's budget can't be read; reset it first with /budget project reset"))
	}
	if tokens > 0 {
		l.st.MaxTokens = tokens
	}
	if calls > 0 {
		l.st.MaxCalls = calls
	}
	return l.saveLocked()
}

// Reset starts the counts again, for a person, and drops a raise. An
// unreadable file is replaced; an open breaker stays open.
func (l *Ledger) Reset() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	open := l.st.Open && l.bad == ""
	st := State{V: 1, Since: l.now().UTC()}
	if open {
		st.Open, st.OpenedAt, st.Reason, st.RateLimited = true, l.st.OpenedAt, l.st.Reason, l.st.RateLimited
	}
	l.st, l.bad = st, ""
	return l.saveLocked()
}

// Resume closes the breaker, for a person.
func (l *Ledger) Resume() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.st.Open {
		return errors.New(i18n.T("the breaker isn't open"))
	}
	l.st.Open, l.st.OpenedAt, l.st.Reason, l.st.RateLimited = false, time.Time{}, "", 0
	return l.saveLocked()
}

func (l *Ledger) saveLocked() error {
	if l.bad != "" {
		return nil // never write over a file a person must look at
	}
	b, err := json.MarshalIndent(l.st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return err
	}
	tmp := l.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, l.path)
}

// Estimate is about how many tokens req's input is: a character count over
// 4, like the context estimate. It is a guess, never a provider's count.
func Estimate(req provider.Request) int {
	n := len(req.System)
	for _, m := range req.Messages {
		n += len(m.Text)
	}
	return n/4 + 1
}
