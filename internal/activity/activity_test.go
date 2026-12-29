package activity

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

var t0 = time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)

// fakeKey looks like a provider's key and isn't one. It is put together here
// so no scanner takes this file for a leak.
var fakeKey = "gh" + "p_" + "a8Kd02mPq7Zx41LtVb93NcRw65YsHe1UfJg0"

type rec struct {
	*Store
	t  *testing.T
	at time.Time
}

func newRec(t *testing.T) *rec {
	r := &rec{t: t, at: t0}
	r.Store = New(func() time.Time { return r.at })
	return r
}

// ev follows an event one second after the last.
func (r *rec) ev(name string, k moon.EventKind, tool *provider.ToolInfo) {
	r.at = r.at.Add(time.Second)
	r.Follow(moon.Event{Moon: name, Kind: k, Tool: tool, At: r.at})
}

func (r *rec) call(name, id string) {
	r.ev(name, moon.EventToolCall, &provider.ToolInfo{ID: id, Name: "Bash", Input: `{"command":"make ` + id + `"}`})
}

func (r *rec) result(name, id, out string) {
	r.ev(name, moon.EventToolResult, &provider.ToolInfo{ID: id, Name: "Bash", Output: out})
}

func (r *rec) page(q mission.ActivityRequest) mission.ActivityPage {
	r.t.Helper()
	p, err := r.Activity(r.t.Context(), q)
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

func (r *rec) text(seq int64) mission.ActivityText {
	r.t.Helper()
	return *r.page(mission.ActivityRequest{Row: seq}).Text
}

// shape is the rows in short: agent, kind, state, time taken.
func shape(rows []mission.ActivityRow) string {
	var out []string
	for _, r := range rows {
		s := fmt.Sprintf("%s:%s:%s", r.Agent, r.Kind, r.State)
		if d, ok := r.Took(); ok {
			s += ":" + d.String()
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func (r *rec) want(want string) {
	r.t.Helper()
	if got := shape(r.page(mission.ActivityRequest{}).Rows); got != want {
		r.t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestJoinsCallsAndResults(t *testing.T) {
	r := newRec(t)
	r.ev("a", moon.EventTurnStart, nil)
	r.ev("b", moon.EventTurnStart, nil)
	r.call("a", "1")
	r.call("b", "1") // the same ID from another moon is another call
	r.call("a", "2")
	r.result("a", "2", "two") // out of order
	r.result("a", "1", "one")
	r.result("a", "1", "one again")
	r.want("a:turn:running b:turn:running a:tool:done:4s b:tool:running a:tool:done:1s")
	if x := r.text(3); x.Output != "one" || x.Input != `{"command":"make 1"}` {
		t.Errorf("text %+v", x)
	}
	r.ev("a", moon.EventTurnDone, nil)
	r.ev("b", moon.EventCancelled, nil)
	r.want("a:turn:done:8s b:turn:cancelled:8s a:tool:done:4s b:tool:no_result a:tool:done:1s")
	r.result("b", "1", "late")
	r.want("a:turn:done:8s b:turn:cancelled:8s a:tool:done:4s b:tool:done:7s a:tool:done:1s")
}

func TestResultWithoutItsCall(t *testing.T) {
	r := newRec(t)
	r.ev("a", moon.EventTurnStart, nil)
	r.result("a", "x", "out") // OpenCode sends only this
	r.result("a", "x", "out")
	r.result("a", "", "no ID")
	r.ev("a", moon.EventToolResult, &provider.ToolInfo{ID: "y", Name: "Bash", IsError: true})
	r.want("a:turn:running a:tool:done a:tool:done a:tool:failed")
}

func TestTurnsAndOtherEvents(t *testing.T) {
	r := newRec(t)
	r.Follow(moon.Event{Moon: "a", Kind: moon.EventError, Err: errors.New("no network")}) // its start wasn't seen
	r.ev("a", moon.EventTurnStart, nil)
	r.ev("a", moon.EventDelta, nil)
	r.ev("a", moon.EventToolCall, nil) // nothing to say
	r.Follow(moon.Event{Moon: "a", Kind: moon.EventWarning, Text: "careful"})
	r.Follow(moon.Event{Moon: "a", Kind: moon.EventPermission, Perm: &provider.Permission{Tool: "Bash", Summary: "make"}})
	r.ev("a", moon.EventTurnStart, nil) // the end of the last one was missed
	r.want("a:turn:failed a:turn:no_result:3s a:warning: a:question: a:turn:running")
	if x := r.text(1); x.Output != "no network" {
		t.Errorf("text %+v", x)
	}
}

func TestLongTextAndSecrets(t *testing.T) {
	r := newRec(t)
	edge := maxOutput/2 + margin
	long := func(n int) string { return strings.Repeat("é line\n", n/8) }
	for _, out := range []string{
		long(maxOutput + 100),
		long(4 * edge),
		strings.Repeat("\x1b[31m", maxOutput/10) + "TOKEN=" + fakeKey + "\n" + long(4*edge), // cleaning leaves little
		long(4*edge) + strings.Repeat("\x1b[31m", maxOutput/10) + "TOKEN=" + fakeKey + "\nend\n",
		long(maxOutput/2-20) + "TOKEN=" + fakeKey + "\n" + long(maxOutput),
		long(maxOutput) + "TOKEN=" + fakeKey + "\n" + long(maxOutput/2-20),
		long(edge-20) + "TOKEN=" + fakeKey + "\n" + long(2*edge),
		long(2*edge) + "TOKEN=" + fakeKey + "\n" + long(edge-20),
	} {
		r.result("a", "", out)
		x := r.text(r.seq)
		if len(x.Output)+len(x.Tail) > maxOutput || x.Cut == 0 || !utf8.ValidString(x.Output+x.Tail) {
			t.Errorf("%d and %d bytes, %d cut", len(x.Output), len(x.Tail), x.Cut)
		}
		if strings.Contains(x.Output+x.Tail, fakeKey[4:20]) {
			t.Errorf("a secret near a cut is kept (output of %d)", len(out))
		}
	}
	r.ev("a", moon.EventToolCall, &provider.ToolInfo{ID: "k", Name: "Bash", Input: `{"command":"T=` + fakeKey + ` make\u001b[2J` + long(maxInput) + `"}`})
	p := r.page(mission.ActivityRequest{Row: r.seq})
	if s := p.Rows[0].Summary + p.Text.Input; strings.Contains(s, fakeKey) || strings.Contains(p.Rows[0].Summary, "\x1b") || !p.Text.Redacted {
		t.Errorf("input %q", s[:200])
	}
	if p.Text.InputCut == 0 || len(p.Text.Input) > maxInput || len([]rune(p.Rows[0].Summary)) > maxSummary+1 {
		t.Errorf("%d bytes, %d cut", len(p.Text.Input), p.Text.InputCut)
	}
	r.result("a", "k", "\x1b]0;title\x07ok\x1b[31m red")
	if x := r.text(r.seq); x.Output != "ok red" || !x.Redacted || x.Input == "" {
		t.Errorf("output %q, redacted %v", x.Output, x.Redacted)
	}
}

func (r *rec) checkSize() {
	r.t.Helper()
	n := 0
	for _, a := range r.agents {
		for _, x := range a.rows {
			n += rowSize + x.textSize()
		}
	}
	if n != r.size || n > r.limit {
		r.t.Errorf("size %d, really %d, limit %d", r.size, n, r.limit)
	}
}

func TestLimits(t *testing.T) {
	r := newRec(t)
	for i := range mission.ActivityRows + 7 {
		r.call("a", fmt.Sprint(i))
	}
	r.call("b", "x")
	p := r.page(mission.ActivityRequest{Agent: "a"})
	if len(p.Rows) != mission.ActivityRows || p.Older != 7 || p.Rows[0].Seq != 8 {
		t.Errorf("%d rows from %d, %d older", len(p.Rows), p.Rows[0].Seq, p.Older)
	}
	if p := r.page(mission.ActivityRequest{}); len(p.Rows) != mission.ActivityRows || p.Older != 8 {
		t.Errorf("everyone: %d rows, %d older", len(p.Rows), p.Older)
	}
	if _, err := r.Activity(t.Context(), mission.ActivityRequest{Row: 1}); err == nil {
		t.Error("a row that is gone has no text")
	}
	r.checkSize()

	r = newRec(t)
	r.limit = 10_000
	r.result("a", "1", strings.Repeat("x", 6000))
	r.result("b", "1", strings.Repeat("y", 6000))
	if !r.text(1).Gone || r.text(2).Gone {
		t.Error("the oldest text goes first, and its row stays")
	}
	r.checkSize()
	before := r.page(mission.ActivityRequest{})
	for i := range 40 {
		r.call(fmt.Sprint("m", i), "1")
	}
	r.checkSize()
	if p := r.page(mission.ActivityRequest{Epoch: before.Epoch, After: before.Rev}); p.Epoch == before.Epoch || len(p.Rows) == 0 || len(p.Rows) > r.limit/rowSize {
		t.Errorf("rows went away: epoch %d, %d rows", p.Epoch, len(p.Rows))
	}
}

func TestDropForgetsATask(t *testing.T) {
	r := newRec(t)
	r.call("a", "1")
	r.call("t_1", "1")
	p := r.page(mission.ActivityRequest{})
	r.Drop("t_1")
	r.ev("t_1", moon.EventCancelled, nil) // discarding stops its turn
	r.checkSize()
	next := r.page(mission.ActivityRequest{Epoch: p.Epoch, After: p.Rev})
	if got := shape(mission.MergeActivity(p.Rows, p.Epoch, next)); got != "a:tool:running" {
		t.Error(got)
	}
}

// A reader that asks for what changed ends up with what one that asks for
// everything has, whenever it asks.
func TestChangesAddUpToEverything(t *testing.T) {
	r := newRec(t)
	r.limit = 60_000
	var rows []mission.ActivityRow
	var p mission.ActivityPage
	for i := range 700 {
		name := fmt.Sprint("m", i%3)
		switch i % 7 {
		case 0:
			r.ev(name, moon.EventTurnStart, nil)
		case 5:
			r.result(name, fmt.Sprint(i-3), strings.Repeat("z", i))
		case 6:
			r.ev(name, moon.EventTurnDone, nil)
		default:
			r.call(name, fmt.Sprint(i))
		}
		if i%11 != 0 {
			continue
		}
		next := r.page(mission.ActivityRequest{Epoch: p.Epoch, After: p.Rev})
		rows = mission.MergeActivity(rows, p.Epoch, next)
		p = next
		if want := r.page(mission.ActivityRequest{}).Rows; fmt.Sprint(rows) != fmt.Sprint(want) {
			t.Fatalf("after %d events: %d rows, want %d", i+1, len(rows), len(want))
		}
	}
	r.checkSize()
}

func TestTogether(t *testing.T) {
	r := newRec(t)
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for j := range 200 {
				name := fmt.Sprint("m", i)
				r.Follow(moon.Event{Moon: name, Kind: moon.EventToolCall, At: t0, Tool: &provider.ToolInfo{ID: fmt.Sprint(j), Name: "Read"}})
				_, _ = r.Activity(t.Context(), mission.ActivityRequest{})
				if j == 150 && i > 1 {
					r.Drop(name)
				}
			}
		})
	}
	wg.Wait()
	r.checkSize()
}

func BenchmarkFollowHugeOutput(b *testing.B) {
	s := New(time.Now)
	out := strings.Repeat("ok  github.com/x/y/internal/thing 0.123s token count 12\n", 20_000)
	b.SetBytes(int64(len(out)))
	for b.Loop() {
		s.Follow(moon.Event{Moon: "a", Kind: moon.EventToolResult, At: t0, Tool: &provider.ToolInfo{Name: "Bash", Output: out}})
	}
}
