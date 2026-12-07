package usage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const state = "testdata/state"

func find(rows []Row, name string) Row {
	for _, r := range rows {
		if r.Name == name {
			return r
		}
	}
	return Row{}
}

func TestReportByMoon(t *testing.T) {
	rows, err := Report([]string{state, state + "/"}, ByMoon, time.Time{}) // the same folder twice counts once
	if err != nil {
		t.Fatal(err)
	}
	// moon-a: 2 turns (120+240) + group turn 25 + group summary 20+6 = 411
	a := find(rows, "moon-a")
	if a.In != 340 || a.Cached != 500 || a.Out != 71 || a.Records != 4 {
		t.Errorf("moon-a %+v", a)
	}
	if a.CostKnown {
		t.Errorf("moon-a cost must be unknown: its group turns have no cost")
	}
	// moon-b: turn 60 + channel refresh 35 + group turn 36 = 131
	if b := find(rows, "moon-b"); b.Tokens() != 131 || b.CostKnown {
		t.Errorf("moon-b %+v", b)
	}
	if rows[0].Name != "moon-a" {
		t.Errorf("rows not sorted by tokens: %+v", rows)
	}
}

func TestReportByChannelAndGroup(t *testing.T) {
	ch, _ := Report([]string{state}, ByChannel, time.Time{})
	if len(ch) != 1 || ch[0].Name != "#frontend" || ch[0].Tokens() != 35 {
		t.Errorf("channels %+v", ch)
	}
	gr, _ := Report([]string{state}, ByGroup, time.Time{})
	if len(gr) != 1 || gr[0].Label != "naming" || gr[0].Tokens() != 87 {
		t.Errorf("groups %+v (want the group.json total, summary included)", gr)
	}
}

func TestReportSinceAndCost(t *testing.T) {
	since := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	rows, _ := Report([]string{state}, ByMoon, since)
	if a := find(rows, "moon-a"); a.Tokens() != 240+25+26 {
		t.Errorf("since filter: moon-a %+v", a)
	}
	old, _ := Report([]string{state}, ByMoon, time.Date(2026, 12, 1, 10, 3, 0, 0, time.UTC))
	if len(old) != 1 || old[0].Name != "moon-a" || old[0].Tokens() != 26 {
		t.Errorf("only the summary is after 10:03: %+v", old)
	}
}

func TestCostKnownWhenEveryRecordHasIt(t *testing.T) {
	rows, _ := Report([]string{state}, ByMoon, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	for _, r := range rows {
		if r.CostKnown || r.CostUSD != 0 {
			t.Errorf("%s: cost shown although a record has none: %+v", r.Name, r)
		}
	}
}

func TestEmptyState(t *testing.T) {
	dir := t.TempDir()
	rs, err := Report([]string{dir, "testdata/missing"}, ByMoon, time.Time{})
	if err != nil || len(rs) != 0 {
		t.Fatalf("empty dirs: %v %+v", err, rs)
	}
}

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	for in, want := range map[string]time.Time{
		"":           {},
		"7d":         now.AddDate(0, 0, -7),
		"12h":        now.Add(-12 * time.Hour),
		"2026-11-30": time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC),
	} {
		got, ok := ParseSince(in, now)
		if !ok || !got.Equal(want) {
			t.Errorf("ParseSince(%q) = %v %v, want %v", in, got, ok, want)
		}
	}
	for _, bad := range []string{"x", "-3d", "0h"} {
		if _, ok := ParseSince(bad, now); ok {
			t.Errorf("ParseSince(%q) accepted", bad)
		}
	}
}

func TestCostShownWhenKnown(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "moons", "m"), 0o700); err != nil {
		t.Fatal(err)
	}
	log := `{"v":1,"ts":"2026-12-01T10:00:00Z","role":"assistant","usage":{"in":10,"out":2,"cost_usd":0.5}}` + "\n" +
		`{"v":1,"ts":"2026-12-01T10:01:00Z","role":"assistant","usage":{"in":10,"out":2,"cost_usd":0.25}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "moons", "m", "log.jsonl"), []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	rows, _ := Report([]string{dir}, ByMoon, time.Time{})
	if len(rows) != 1 || !rows[0].CostKnown || rows[0].CostUSD != 0.75 {
		t.Errorf("rows %+v", rows)
	}
}
