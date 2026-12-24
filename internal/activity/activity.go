// Package activity keeps what the running moons and tasks did: their turns,
// tool calls, questions and warnings (docs/adr/0012-engineering-views.md).
// It is in memory only and bounded, and known secrets are cut out before
// anything is kept. It never says more than the events did.
package activity

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// Limits.
const (
	maxInput   = 4 << 10
	maxOutput  = 64 << 10
	maxAll     = 16 << 20
	maxSummary = 200     // runes
	rowSize    = 400     // about what a row takes besides its text
	margin     = 8 << 10 // read past what is kept, longer than any secret
)

// Store is the activity of one session. The zero value isn't ready: use New.
type Store struct {
	mu     sync.Mutex
	now    func() time.Time
	limit  int
	since  time.Time
	epoch  int64
	seq    int64
	rev    int64
	size   int
	agents map[string]*agent
	gone   map[string]bool // dropped: what still comes from them isn't kept
}

type agent struct {
	rows    []*row // by Seq
	dropped int
	turn    int  // counts its turns
	open    *row // the turn that runs
}

type row struct {
	mission.ActivityRow
	call string // the provider's ID of a tool call
	turn int
	text mission.ActivityText
}

func (r *row) textSize() int { return len(r.text.Input) + len(r.text.Output) + len(r.text.Tail) }

// New is an empty store that starts now.
func New(now func() time.Time) *Store {
	at := now()
	return &Store{now: now, limit: maxAll, since: at, epoch: at.UnixNano(), agents: map[string]*agent{}, gone: map[string]bool{}}
}

// Follow adds what e says. A piece of a reply or a change of state adds
// nothing.
func (s *Store) Follow(e moon.Event) {
	if e.At.IsZero() {
		e.At = s.now()
	}
	// Cleaning a long output takes a while: before the lock.
	var text mission.ActivityText
	var summary, tool string
	switch e.Kind {
	case moon.EventToolCall, moon.EventToolResult:
		if e.Tool == nil {
			return
		}
		tool = e.Tool.Name
		summary = input(&text, e.Tool.Input)
		if e.Kind == moon.EventToolResult {
			output(&text, e.Tool.Output)
		}
	case moon.EventPermission:
		if e.Perm == nil {
			return
		}
		tool = e.Perm.Tool
		summary = input(&text, e.Perm.Summary)
	case moon.EventWarning:
		summary = input(&text, e.Text)
	case moon.EventError:
		if e.Err != nil {
			output(&text, e.Err.Error())
		}
	case moon.EventTurnStart, moon.EventTurnDone, moon.EventCancelled:
	case moon.EventState, moon.EventDelta, moon.EventCompacted, moon.EventScript:
		return
	default:
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gone[e.Moon] {
		return
	}
	a := s.agents[e.Moon]
	if a == nil {
		a = &agent{}
		s.agents[e.Moon] = a
	}
	add := func(kind mission.ActivityEvent, state mission.ActivityState) *row {
		s.seq++
		r := &row{turn: a.turn, text: text, ActivityRow: mission.ActivityRow{Seq: s.seq, Agent: e.Moon, Kind: kind, State: state, At: e.At, Tool: tool, Summary: summary}}
		a.rows = append(a.rows, r)
		s.size += rowSize + r.textSize()
		s.touch(r)
		return r
	}
	switch e.Kind {
	case moon.EventTurnStart:
		s.endTurn(a, mission.ActNoResult, e.At)
		a.turn++
		a.open = add(mission.ActTurn, mission.ActRunning)
	case moon.EventTurnDone, moon.EventCancelled, moon.EventError:
		state := map[moon.EventKind]mission.ActivityState{moon.EventTurnDone: mission.ActDone, moon.EventCancelled: mission.ActCancelled, moon.EventError: mission.ActFailed}[e.Kind]
		r := a.open
		if r == nil {
			r = add(mission.ActTurn, state)
			r.NoStart, r.End = true, e.At
		} else {
			s.setText(r, text)
		}
		s.endTurn(a, state, e.At)
	case moon.EventToolCall:
		add(mission.ActTool, mission.ActRunning).call = e.Tool.ID
	case moon.EventToolResult:
		state := mission.ActDone
		if e.Tool.IsError {
			state = mission.ActFailed
		}
		r := a.find(e.Tool.ID)
		ended := r != nil && (r.State == mission.ActDone || r.State == mission.ActFailed)
		switch {
		case ended && r.turn == a.turn:
			return // the same result again
		case r == nil || ended: // only the end is known
			r = add(mission.ActTool, state)
			r.call, r.NoStart, r.End = e.Tool.ID, true, e.At
		default:
			r.State, r.End = state, e.At
			text.Input, text.InputCut = r.text.Input, r.text.InputCut
			text.Redacted = text.Redacted || r.text.Redacted
			s.setText(r, text)
		}
	case moon.EventPermission:
		add(mission.ActQuestion, "")
	case moon.EventWarning:
		add(mission.ActWarning, "")
	}
	s.trim(a)
}

// find is the newest call with the provider's ID.
func (a *agent) find(id string) *row {
	if id == "" {
		return nil
	}
	for _, r := range slices.Backward(a.rows) {
		if r.Kind == mission.ActTool && r.call == id {
			return r
		}
	}
	return nil
}

func (s *Store) touch(r *row) {
	s.rev++
	r.Rev = s.rev
}

func (s *Store) setText(r *row, t mission.ActivityText) {
	s.size -= r.textSize()
	r.text = t
	s.size += r.textSize()
	s.touch(r)
}

// endTurn ends the open turn. Its calls without a result won't get one,
// unless it comes late.
func (s *Store) endTurn(a *agent, state mission.ActivityState, at time.Time) {
	if a.open != nil {
		a.open.State, a.open.End = state, at
		s.touch(a.open)
		a.open = nil
	}
	for _, r := range slices.Backward(a.rows) {
		if r.turn != a.turn {
			break
		}
		if r.Kind == mission.ActTool && r.State == mission.ActRunning {
			r.State = mission.ActNoResult
			s.touch(r)
		}
	}
}

// trim keeps the limits: rows of a, then all the text, oldest first.
func (s *Store) trim(a *agent) {
	if n := len(a.rows) - mission.ActivityRows; n > 0 {
		for _, r := range a.rows[:n] {
			s.size -= rowSize + r.textSize()
		}
		a.rows = slices.Delete(a.rows, 0, n)
		a.dropped += n
	}
	for s.size > s.limit {
		var old *row
		var of *agent
		for _, b := range s.agents {
			for _, r := range b.rows {
				if r.textSize() > 0 && (old == nil || r.Seq < old.Seq) {
					old = r
				}
				if r.textSize() > 0 {
					break
				}
			}
			if len(b.rows) > 0 && (of == nil || b.rows[0].Seq < of.rows[0].Seq) {
				of = b
			}
		}
		switch {
		case old != nil:
			s.setText(old, mission.ActivityText{Gone: true})
		case of != nil:
			s.size -= rowSize
			of.rows = slices.Delete(of.rows, 0, 1)
			of.dropped++
			s.epoch++
		default:
			return
		}
	}
}

// Drop forgets a discarded task for good: a task's ID is never used again.
func (s *Store) Drop(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gone[name] = true
	a := s.agents[name]
	if a == nil {
		return
	}
	for _, r := range a.rows {
		s.size -= rowSize + r.textSize()
	}
	delete(s.agents, name)
	s.epoch++
}

// Activity answers q. It changes nothing.
func (s *Store) Activity(_ context.Context, q mission.ActivityRequest) (mission.ActivityPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := mission.ActivityPage{Since: s.since, Epoch: s.epoch, Rev: s.rev}
	var rows []*row
	for name, a := range s.agents {
		if q.Agent == "" || q.Agent == name {
			rows = append(rows, a.rows...)
			p.Older += a.dropped
		}
	}
	if q.Row != 0 {
		for _, r := range rows {
			if r.Seq == q.Row {
				t := r.text
				p.Rows, p.Text = []mission.ActivityRow{r.ActivityRow}, &t
				return p, nil
			}
		}
		return p, i18n.New("this row isn't kept any more")
	}
	slices.SortFunc(rows, func(a, b *row) int { return cmp.Compare(a.Seq, b.Seq) })
	if n := len(rows) - mission.ActivityRows; n > 0 {
		p.Older += n
		rows = rows[n:]
	}
	for _, r := range rows {
		if q.Epoch != s.epoch || r.Rev > q.After {
			p.Rows = append(p.Rows, r.ActivityRow)
		}
	}
	return p, nil
}

// input keeps the start of a call's input, and returns its one-line summary.
func input(t *mission.ActivityText, raw string) string {
	var all int
	t.Input, all = start(raw, maxInput, &t.Redacted)
	t.InputCut = all - len(t.Input)
	line, _ := start(readable(raw), 4*maxSummary, &t.Redacted)
	line = strings.Join(strings.Fields(line), " ")
	if r := []rune(line); len(r) > maxSummary {
		line = string(r[:maxSummary]) + "…"
	}
	return line
}

// output keeps both ends of a long output.
func output(t *mission.ActivityText, raw string) {
	if len(raw) <= maxOutput+margin {
		text := clean(raw, &t.Redacted)
		if len(text) <= maxOutput {
			t.Output = text
			return
		}
		t.Output, t.Tail = head(text, maxOutput/2), tail(text, maxOutput/2)
		t.Cut = len(text) - len(t.Output) - len(t.Tail)
		return
	}
	t.Output, _ = start(raw, maxOutput/2, &t.Redacted)
	end := clean(tail(raw, maxOutput/2+margin), &t.Redacted)
	t.Tail = tail(end, min(maxOutput/2, len(end)-margin))
	t.Cut = len(raw) - len(t.Output) - len(t.Tail)
}

// start is at most the first keep bytes of raw, cleaned, and how long all of
// it is. It reads only margin bytes more, and never keeps the last margin of
// what it read: a secret cut in two there can't be recognized.
func start(raw string, keep int, redacted *bool) (string, int) {
	if len(raw) <= keep+margin {
		text := clean(raw, redacted)
		return head(text, keep), len(text)
	}
	text := clean(head(raw, keep+margin), redacted)
	return head(text, min(keep, len(text)-margin)), len(raw)
}

func clean(s string, redacted *bool) string {
	s = termtext.Clean(strings.ToValidUTF8(s, "\uFFFD"))
	out, _ := watch.Scan(watch.Reply, s)
	*redacted = *redacted || out != s
	return out
}

// head is the first n bytes of s, and tail the last, never half a character.
func head(s string, n int) string {
	if n = max(n, 0); len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func tail(s string, n int) string {
	i := max(len(s)-max(n, 0), 0)
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return s[i:]
}

// readable is the part of a tool's input that says what it does, when it is
// one of the usual ones; else the input.
func readable(in string) string {
	var v map[string]any
	if json.Unmarshal([]byte(in), &v) == nil {
		for _, k := range []string{"command", "file_path", "path", "pattern", "url"} {
			if s, ok := v[k].(string); ok && s != "" {
				return s
			}
		}
	}
	if in == "{}" || in == "null" {
		return ""
	}
	return in
}
