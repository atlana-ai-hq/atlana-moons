package cli

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// lingering streams until it is cancelled, then takes a while to end, as a
// provider's process does: the moon writes its records only after that.
type lingering struct{ quiet }

func (lingering) Stream(ctx context.Context, _ provider.Request) (<-chan provider.Event, error) {
	ch := make(chan provider.Event, 1)
	ch <- provider.Event{Kind: provider.EventTextDelta, Text: "partial"}
	go func() {
		<-ctx.Done()
		time.Sleep(200 * time.Millisecond)
		close(ch)
	}()
	return ch, nil
}

// files lists every file under dir with its size and time, so two listings
// differ when anything was written in between.
func files(t *testing.T, dir string) string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			out = append(out, fmt.Sprintf("%s %d %d", p, info.Size(), info.ModTime().UnixNano()))
		}
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, "\n")
}

func waitRunning(t *testing.T, m tui.Moon) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for m.State() != moon.Running {
		if time.Now().After(deadline) {
			t.Fatalf("%s never ran: %s", m.Name(), m.State())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Closing a session waits for what its moons and tasks are still writing:
// a turn in flight is cancelled and its records are written before Close
// returns, so nothing changes in the project afterwards.
func TestCloseWaitsForWrites(t *testing.T) {
	ta := newTaskApp(t)
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: ta.env, Drivers: []provider.Driver{lingering{}}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	go func() {
		for r := range s.Approvals().Requests() {
			r.Reply <- true
		}
	}()
	ctx := context.Background()
	chat := s.Moons()[0]
	drainMoon(chat)
	if err := chat.Send(ctx, "a long question"); err != nil {
		t.Fatal(err)
	}
	tk, _, err := s.Delegator().Delegate(ctx, "dev", "a long job", "dev")
	if err != nil {
		t.Fatal(err)
	}
	drainMoon(tk)
	waitRunning(t, chat)
	waitRunning(t, tk)

	start := time.Now()
	s.Close()
	if took := time.Since(start); took < 200*time.Millisecond || took > shutdownWait {
		t.Errorf("close took %s: it didn't wait for the turns to end", took)
	}
	if chat.State() == moon.Running || tk.State() == moon.Running {
		t.Errorf("still running after close: chat %s, task %s", chat.State(), tk.State())
	}
	state := filepath.Join(ta.env.Cwd, ".moons", "state")
	before := files(t, state)
	time.Sleep(400 * time.Millisecond)
	if after := files(t, state); after != before {
		t.Errorf("files changed after close:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	s.Close() // a second close does nothing
}
