package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

func TestReportByModel(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "moons", "moon-a", "log.jsonl")
	os.MkdirAll(filepath.Dir(p), 0o755)
	recs := []store.Record{
		{TS: time.Now(), Role: store.RoleAssistant, Usage: &store.Usage{In: 10, Out: 2}},
		{TS: time.Now(), Role: store.RoleAssistant, Usage: &store.Usage{In: 13, Out: 5, Model: "local qwen",
			Tried: []store.Usage{{In: 3, Model: "opencode free"}}}},
	}
	f, _ := os.Create(p)
	for _, r := range recs {
		b, _ := json.Marshal(r)
		f.Write(append(b, '\n'))
	}
	f.Close()
	rows, err := Report([]string{dir}, ByModel, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]int{}
	for _, r := range rows {
		got[r.Name] = [2]int{r.In, r.Out}
	}
	want := map[string][2]int{"moon-a · own model": {10, 2}, "moon-a · local qwen": {10, 5}, "moon-a · opencode free": {3, 0}}
	if len(got) != len(want) {
		t.Fatalf("rows %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %v want %v", k, got[k], v)
		}
	}
	byMoon, _ := Report([]string{dir}, ByMoon, time.Time{})
	if len(byMoon) != 1 || byMoon[0].In != 23 {
		t.Errorf("by moon %+v: the split must add up", byMoon)
	}
}
