package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// member replies from a script; block makes it wait for its turn to be cancelled.
type member struct {
	name    string
	replies []string
	block   bool
	n       int
}

func (f *member) Name() string { return f.name }
func (f *member) Lead() bool   { return false }
func (f *member) Ask(ctx context.Context, _ string, delta func(string)) (string, provider.Usage, error) {
	if f.block {
		delta("thinking about it")
		<-ctx.Done()
		return "", provider.Usage{}, ctx.Err()
	}
	f.n++
	r := f.replies[min(f.n, len(f.replies))-1]
	delta(r)
	return r, provider.Usage{In: 100, Out: 20}, nil
}

func groupModel(t *testing.T, members ...*member) (*Model, *group.Manager) {
	t.Helper()
	by := map[string]group.Member{}
	var moons []Moon
	for _, mb := range members {
		by[mb.name] = mb
		moons = append(moons, newFake(mb.name))
	}
	g := &group.Manager{Dir: t.TempDir(), Members: func(n string) (group.Member, bool) { x, ok := by[n]; return x, ok },
		Now: func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }}
	m := model(moons...)
	WithGroups(g, group.Limits{MaxTurns: 12, MaxTokens: 200000})(m)
	return m, g
}

// pump feeds group events to the model until done says stop.
func pump(t *testing.T, m *Model, g *group.Manager, done func(group.Event) bool) {
	t.Helper()
	for {
		select {
		case e := <-g.Events():
			m.Update(GroupEventMsg{e})
			if done(e) {
				m.Update(frameMsg{})
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no group event")
		}
	}
}

func atLimit(e group.Event) bool { return e.Kind == group.EventStatus && e.Info.AtLimit }

func TestGroupOpenFrame(t *testing.T) {
	m, g := groupModel(t, &member{name: "moon-a", replies: []string{"Use a sidebar."}}, &member{name: "moon-b", block: true})
	command(m, `/group "Layout of the settings page" @moon-a @moon-b --max-turns 6`)
	pump(t, m, g, func(e group.Event) bool { return e.Kind == group.EventDelta && e.From == "moon-b" })
	golden.RequireEqual(t, frame(m))
	id, _ := m.currentGroup()
	_ = g.Close(id, group.ReasonUser)
}

func TestGroupLimitAndExtendFrame(t *testing.T) {
	m, g := groupModel(t, &member{name: "moon-a", replies: []string{"A1", "A2"}}, &member{name: "moon-b", replies: []string{"B1", "B2"}})
	command(m, `/group "naming" @moon-a @moon-b --max-turns 2`)
	pump(t, m, g, atLimit)
	golden.RequireEqual(t, frame(m))

	command(m, "/extend 2")
	pump(t, m, g, atLimit)
	if out := frame(m); !strings.Contains(out, "turn 4/4") || !strings.Contains(out, "A2") {
		t.Errorf("extend didn't run two more turns:\n%s", out)
	}
	command(m, "/close")
	pump(t, m, g, func(e group.Event) bool { return e.Kind == group.EventStatus && e.Info.Status == group.Closed })
	if out := frame(m); !strings.Contains(out, "Closed by you.") || !strings.Contains(out, "✓ naming") {
		t.Errorf("closed group:\n%s", out)
	}
}

func TestGroupResolvedFrame(t *testing.T) {
	m, g := groupModel(t,
		&member{name: "moon-a", replies: []string{"Go with tabs.\nRESOLVED: tabs"}},
		&member{name: "moon-b", replies: []string{"Agreed.\nRESOLVED: tabs"}})
	command(m, `/group "tabs or spaces" @moon-a @moon-b`)
	pump(t, m, g, func(e group.Event) bool { return e.Kind == group.EventStatus && e.Info.Status == group.Closed })
	golden.RequireEqual(t, frame(m))
}

func TestGroupCommandErrors(t *testing.T) {
	m, _ := groupModel(t, &member{name: "moon-a"}, &member{name: "moon-b"})
	for _, c := range []struct{ line, want string }{
		{`/group "x" @moon-a`, "/group · members"}, // a missing member is asked for (US-12)
		{`/group "x" @moon-a @nobody`, "there is no such moon"},
		{`/group "x" @moon-a @moon-b --max-turns zero`, "usage: /group"},
		{"/close", "select a group first"},
		{"/extend 3", "select a group first"},
	} {
		m.ta.Reset() // a failed command keeps its text in the prompt
		m.pal.asking = nil
		command(m, c.line)
		if out := frame(m); !strings.Contains(out, c.want) {
			t.Errorf("%s: want %q in\n%s", c.line, c.want, out)
		}
	}
}

func TestParseGroup(t *testing.T) {
	s, err := parseGroup([]string{"a topic", "@x", "#ch", "@y", "--max-tokens", "500"}, group.Limits{MaxTurns: 12, MaxTokens: 1000})
	if err != nil || s.Topic != "a topic" || s.Channel != "#ch" || len(s.Members) != 2 || s.Limits != (group.Limits{MaxTurns: 12, MaxTokens: 500}) {
		t.Errorf("%+v %v", s, err)
	}
}

func summarized(e group.Event) bool {
	return e.Kind == group.EventStatus && e.Info.Status == group.Closed && (e.Info.Summary != "" || e.Info.SummaryError != "")
}

// A closed group reads as history: transcript, decision summary, read-only.
func TestGroupHistoryFrame(t *testing.T) {
	m, g := groupModel(t,
		&member{name: "moon-a", replies: []string{"Tabs.\nRESOLVED: tabs"}},
		&member{name: "moon-b", replies: []string{"Agreed.\nRESOLVED: tabs"}})
	g.Summarize = func(context.Context, group.Info, []group.Turn) (string, provider.Usage, error) {
		return "Decision: tabs\nNext steps:\n- update the linter\nOpen points:\n- none", provider.Usage{In: 30, Out: 10}, nil
	}
	command(m, `/group "tabs" @moon-a @moon-b`)
	pump(t, m, g, summarized)
	m.vp.GotoBottom()
	golden.RequireEqual(t, frame(m))

	typeText(m, "one more thing")
	m.Update(press("enter"))
	if out := frame(m); !strings.Contains(out, "history is read-only") {
		t.Errorf("a closed group must not take input:\n%s", out)
	}
}

func TestGroupSummaryRetry(t *testing.T) {
	m, g := groupModel(t,
		&member{name: "moon-a", replies: []string{"RESOLVED: tabs"}},
		&member{name: "moon-b", replies: []string{"RESOLVED: tabs"}})
	fail := true
	g.Summarize = func(context.Context, group.Info, []group.Turn) (string, provider.Usage, error) {
		if fail {
			return "", provider.Usage{}, context.DeadlineExceeded
		}
		return "Decision: tabs", provider.Usage{}, nil
	}
	command(m, `/group "tabs" @moon-a @moon-b`)
	pump(t, m, g, summarized)
	if out := frame(m); !strings.Contains(out, "type /summarize to retry") {
		t.Fatalf("failure not shown:\n%s", out)
	}
	fail = false // the summarizer runs only after /summarize below
	command(m, "/summarize tabs")
	pump(t, m, g, func(e group.Event) bool { return e.Kind == group.EventStatus && e.Info.Summary != "" })
	if out := frame(m); !strings.Contains(out, "Decision summary") {
		t.Errorf("retry not shown:\n%s", out)
	}
}
