package session

import (
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// What a client that attaches in the middle of a turn gets of it. A client
// queues these before anything reads them, so their number has a limit.
const (
	maxTurnTools = 200     // the newest tool calls and results
	maxTurnTool  = 8 << 10 // bytes of a tool's input, and of its output
)

// turnLog is the turn a moon is on: what was asked, its reply so far and its
// tool calls. It is empty between turns.
type turnLog struct {
	seq    uint64      // the moon's events so far, those between turns too
	events []MoonEvent // pieces of the reply that follow each other are one
	text   strings.Builder
	piece  MoonEvent // the last piece of the reply; its text is in text
	tools  int
}

// add notes w, the moon's next event, and returns its number.
func (t *turnLog) add(w MoonEvent) uint64 {
	t.seq++
	switch w.Kind {
	case moon.EventTurnStart:
		t.reset()
		t.events = append(t.events, w)
	case moon.EventDelta:
		if len(t.events) == 0 {
			break // not in a turn
		}
		t.text.WriteString(w.Text)
		t.piece = w
	case moon.EventToolCall, moon.EventToolResult:
		if len(t.events) == 0 || w.Tool == nil {
			break
		}
		t.flush()
		tool := *w.Tool
		tool.Input, tool.Output = cutTool(tool.Input), cutTool(tool.Output)
		w.Tool = &tool
		t.events = append(t.events, w)
		if t.tools++; t.tools > maxTurnTools {
			t.dropTool()
		}
	case moon.EventTurnDone, moon.EventCancelled, moon.EventError:
		t.reset()
	}
	return t.seq
}

func (t *turnLog) reset() {
	t.events, t.tools, t.piece = nil, 0, MoonEvent{}
	t.text.Reset()
}

func (t *turnLog) flush() {
	if t.text.Len() > 0 {
		t.piece.Text = t.text.String()
		t.events = append(t.events, t.piece)
		t.text.Reset()
	}
}

// dropTool leaves the oldest tool event out and joins the reply around it.
// The reply itself stays whole: a client counts on it when the turn ends.
func (t *turnLog) dropTool() {
	for i, e := range t.events {
		if e.Tool == nil {
			continue
		}
		t.events = append(t.events[:i], t.events[i+1:]...)
		t.tools--
		if i < len(t.events) && t.events[i-1].Kind == moon.EventDelta && t.events[i].Kind == moon.EventDelta {
			t.events[i].Text = t.events[i-1].Text + t.events[i].Text
			t.events = append(t.events[:i-1], t.events[i:]...)
		}
		return
	}
}

// now is the turn so far; nil between turns.
func (t *turnLog) now() []MoonEvent {
	out := append([]MoonEvent(nil), t.events...)
	if t.text.Len() > 0 {
		p := t.piece
		p.Text = t.text.String()
		out = append(out, p)
	}
	return out
}

func cutTool(s string) string {
	if len(s) <= maxTurnTool {
		return s
	}
	return strings.ToValidUTF8(s[:maxTurnTool], "") + "…"
}

// sendMoon sends an event of the moon named name to every client.
func (s *Server) sendMoon(name string, w MoonEvent, state moon.State, total provider.Usage) {
	s.mu.Lock()
	t := s.turns[name]
	if t == nil {
		t = &turnLog{}
		s.turns[name] = t
	}
	seq := t.add(w)
	s.mu.Unlock()
	s.broadcast(TypeMoon, MoonUpdate{Event: w, State: state, Total: total, Seq: seq})
}

// withTurn is mi with the turn its moon is on, for a client that attaches.
func (s *Server) withTurn(name string, mi MoonInfo) MoonInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.turns[name]; t != nil {
		mi.Turn, mi.Seq = t.now(), t.seq
	}
	return mi
}
