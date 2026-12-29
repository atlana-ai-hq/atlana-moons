package session

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

func (r *rig) say(kind moon.EventKind, text string) {
	r.moon.events <- moon.Event{Moon: "moon-a", Kind: kind, Text: text}
}

func (r *rig) tool(kind moon.EventKind, out string) {
	r.moon.events <- moon.Event{Moon: "moon-a", Kind: kind, Tool: &provider.ToolInfo{ID: "1", Name: "Bash", Input: `{"command":"make"}`, Output: out}}
}

// A terminal that attaches in the middle of a turn shows what was asked, the
// tool calls and the reply so far, and then goes on live.
func TestAttachInTheMiddleOfATurn(t *testing.T) {
	for _, ui := range []string{tui.UIClassic, tui.UIMission} {
		t.Run(ui, func(t *testing.T) {
			r := newRig(t)
			first := newTerminal(t, r.ctx, r.attach(t), tui.UIClassic)
			r.say(moon.EventTurnStart, "count to four")
			r.say(moon.EventDelta, "one ")
			r.tool(moon.EventToolCall, "")
			r.tool(moon.EventToolResult, "made it")
			r.say(moon.EventDelta, "two ")
			r.say(moon.EventDelta, "three ")
			first.Shows("three")

			b := newTerminal(t, r.ctx, r.attach(t), ui)
			if ui == tui.UIMission {
				b.Key('c')
			}
			b.Shows("count to four", "one", "made it", "two three")
			r.say(moon.EventDelta, "four")
			b.Shows("two three four")
			r.say(moon.EventTurnDone, "one two three four")
			b.Hides("▍")
			for _, s := range []string{"one", "two three four", "count to four"} {
				if n := strings.Count(b.Screen(), s); n != 1 {
					t.Errorf("%q shows %d times:\n%s", s, n, b.Screen())
				}
			}

			// Between turns there is nothing to repeat.
			if ev := r.attach(t).Moons()[0].Events(); len(ev) != 0 {
				t.Errorf("%d events after the turn", len(ev))
			}
		})
	}
}

// An event can come before the welcome, and one the snapshot has can come
// again after it: each piece of the reply shows once.
func TestEveryPieceOfTheReplyComesOnce(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	delta := func(seq int, text string) string {
		u, _ := json.Marshal(MoonUpdate{Event: MoonEvent{Moon: "moon-a", Kind: moon.EventDelta, Text: text}, Seq: uint64(seq)})
		return fmt.Sprintf(`{"v":%d,"type":"moon","body":%s}`+"\n", Version, u)
	}
	go func() {
		bufio.NewReader(a).ReadString('\n') // hello
		snap, _ := json.Marshal(Snapshot{Moons: []MoonInfo{{Spec: (&fakeMoon{name: "moon-a"}).Spec(), Seq: 3,
			Turn: []MoonEvent{{Moon: "moon-a", Kind: moon.EventTurnStart, Text: "go"}, {Moon: "moon-a", Kind: moon.EventDelta, Text: "ab"}}}}})
		fmt.Fprint(a, delta(3, "b"), delta(4, "c"))
		fmt.Fprintf(a, `{"v":%d,"type":"welcome","body":%s}`+"\n", Version, snap)
		fmt.Fprint(a, delta(3, "b"), delta(4, "c"), delta(5, "d"))
	}()
	r, err := Dial(b, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got := ""
	for !strings.HasSuffix(got, "d") {
		got += next(t, r.Moons()[0].Events()).Text + "|"
		got = strings.TrimSuffix(got, "|")
	}
	if got != "goabcd" {
		t.Errorf("got %q", got)
	}
}

// A long turn stays small enough to queue, with its whole reply.
func TestLongTurnIsCut(t *testing.T) {
	l, reply := &turnLog{}, ""
	l.add(MoonEvent{Kind: moon.EventDelta, Text: "of no turn"})
	l.add(MoonEvent{Kind: moon.EventTurnStart, Text: "go"})
	for i := range 3 * maxTurnTools {
		piece := fmt.Sprintf("%d;", i)
		reply += piece
		l.add(MoonEvent{Kind: moon.EventDelta, Text: piece})
		l.add(MoonEvent{Kind: moon.EventToolCall, Tool: &provider.ToolInfo{Name: "Read", Output: strings.Repeat("é", maxTurnTool)}})
	}
	got, tools := "", 0
	ev := l.now()
	for _, e := range ev {
		if e.Kind == moon.EventDelta {
			got += e.Text
		}
		if e.Tool != nil {
			tools++
			if len(e.Tool.Output) > maxTurnTool+len("…") {
				t.Fatalf("a tool's output of %d bytes", len(e.Tool.Output))
			}
		}
	}
	if got != reply || tools != maxTurnTools || len(ev) > 2*maxTurnTools+2 || ev[0].Text != "go" {
		t.Errorf("%d events, %d tools, reply whole: %v", len(ev), tools, got == reply)
	}
	l.add(MoonEvent{Kind: moon.EventCancelled})
	if ev := l.now(); ev != nil {
		t.Errorf("left after the turn: %v", ev)
	}
}
