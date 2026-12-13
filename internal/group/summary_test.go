package group

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

type post struct{ channel, id, text string }

// summaryManager returns a manager whose summarizer fails while *fail is true.
func summaryManager(t *testing.T, fail *bool) (*Manager, *[]post, *sync.Mutex) {
	t.Helper()
	var (
		mu    sync.Mutex
		posts []post
	)
	m := manager(t, t.TempDir(), &fake{name: "a", replies: []string{"RESOLVED: use X"}}, &fake{name: "b", replies: []string{"ok\nRESOLVED: use X"}})
	m.Summarize = func(_ context.Context, info Info, turns []Turn) (string, provider.Usage, error) {
		mu.Lock()
		defer mu.Unlock()
		if *fail {
			return "", provider.Usage{}, errors.New("provider down")
		}
		if !strings.Contains(SummaryPrompt(info, turns), "use X") {
			return "", provider.Usage{}, errors.New("prompt lacks the transcript")
		}
		return "Decision: use X\nNext steps:\n- do it\nOpen points:\n- none", provider.Usage{In: 50, Out: 10, Cached: 7}, nil
	}
	m.Post = func(ch, id, text string) error {
		mu.Lock()
		defer mu.Unlock()
		posts = append(posts, post{ch, id, text})
		return nil
	}
	return m, &posts, &mu
}

// waitSummary waits until the summary is written or marked pending with an error.
func waitSummary(t *testing.T, m *Manager, id string) Info {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, _ := m.Get(id)
		if info.Status != Open && (info.Summary != "" || info.SummaryError != "") && saved(m, info) {
			return info
		}
		if time.Now().After(deadline) {
			t.Fatalf("no summary: %+v", info)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// saved reports whether group.json holds info's summary already: the
// summary shows in memory before it is written, and the test's folder must
// not go while it is.
func saved(m *Manager, info Info) bool {
	b, err := os.ReadFile(filepath.Join(m.Dir, "groups", info.ID, "group.json"))
	var disk Info
	if err != nil || json.Unmarshal(b, &disk) != nil {
		return false
	}
	return disk.Summary == info.Summary && disk.SummaryError == info.SummaryError && disk.SummaryPending == info.SummaryPending
}

func TestSummaryPostedOnClose(t *testing.T) {
	fail := false
	m, posts, mu := summaryManager(t, &fail)
	info, _ := m.Open(context.Background(), Spec{Topic: "x", Members: []string{"a", "b"}, Channel: "#frontend"})
	got := waitSummary(t, m, info.ID)
	if got.SummaryPending || !strings.Contains(got.Summary, "Decision: use X") || !strings.Contains(got.Summary, "Tokens used: 90 (2 turns)") {
		t.Fatalf("summary: %+v", got)
	}
	if got.Usage.Cached != 3+3+7 {
		t.Errorf("cached: want the turns' and the summary's, got %+v", got.Usage)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*posts) != 1 || (*posts)[0] != (post{"#frontend", info.ID, got.Summary}) {
		t.Errorf("posts: %+v", *posts)
	}
}

func TestSummaryFailureAndRetry(t *testing.T) {
	fail := true
	m, posts, mu := summaryManager(t, &fail)
	info, _ := m.Open(context.Background(), Spec{Topic: "x", Members: []string{"a", "b"}, Channel: "#frontend"})
	got := waitSummary(t, m, info.ID)
	if !got.SummaryPending || got.SummaryError == "" || got.Status != Closed {
		t.Fatalf("want closed with summary pending: %+v", got)
	}
	if len(m.Transcript(info.ID)) != 2 {
		t.Error("the transcript must be kept")
	}
	// The pending state survives a restart.
	m2 := manager(t, m.Dir)
	_ = m2.Load()
	if again, _ := m2.Get(info.ID); !again.SummaryPending {
		t.Errorf("pending lost on reload: %+v", again)
	}

	mu.Lock()
	fail = false
	mu.Unlock()
	if err := m.SummarizeGroup(context.Background(), info.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = m.Get(info.ID)
	mu.Lock()
	defer mu.Unlock()
	if got.SummaryPending || got.Summary == "" || len(*posts) != 1 {
		t.Errorf("retry: %+v posts %d", got, len(*posts))
	}
}

func TestSummarizeErrors(t *testing.T) {
	fail := false
	m, _, _ := summaryManager(t, &fail)
	m.Members = manager(t, "", &fake{name: "a", block: true}, &fake{name: "b"}).Members
	info, _ := m.Open(context.Background(), Spec{Topic: "x", Members: []string{"a", "b"}})
	if err := m.SummarizeGroup(context.Background(), info.ID); !errors.Is(err, ErrStillOpen) {
		t.Errorf("open group: %v", err)
	}
	if err := m.SummarizeGroup(context.Background(), "nope"); !errors.Is(err, ErrNoGroup) {
		t.Errorf("unknown group: %v", err)
	}
	_ = m.Close(info.ID, ReasonUser)
}
