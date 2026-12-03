package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func usageEnv(t *testing.T) Env {
	env := claudeEnv(t, "connected")
	env.Cwd = t.TempDir()
	env.DataDir = filepath.Join(t.TempDir(), "data")
	project := filepath.Join(env.Cwd, ".moons", "state")
	put(t, project, map[string]string{
		"moons/moon-a/log.jsonl":        `{"v":1,"ts":"2026-12-01T10:00:00Z","role":"assistant","text":"x","usage":{"in":100,"out":20}}` + "\n",
		"channels/frontend.usage.jsonl": `{"v":1,"ts":"2026-12-01T10:01:00Z","moon":"moon-a","usage":{"in":30,"out":5}}` + "\n",
		"groups/g1/group.json":          `{"v":1,"id":"g1","topic":"naming","members":["moon-a","moon-g"],"status":"closed","opened_at":"2026-12-01T11:00:00Z","usage":{"in":40,"out":10}}`,
		"groups/g1/transcript.jsonl":    `{"v":1,"ts":"2026-12-01T11:01:00Z","turn":1,"from":"moon-g","text":"g","usage":{"in":40,"out":10}}` + "\n",
	})
	put(t, env.DataDir, map[string]string{
		"moons/moon-g/log.jsonl": `{"v":1,"ts":"2026-12-01T09:00:00Z","role":"assistant","text":"x","usage":{"in":7,"out":3,"cost_usd":0.01}}` + "\n",
	})
	return env
}

func TestUsageTables(t *testing.T) {
	env := usageEnv(t)
	code, out, errOut := run(env, "usage")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	golden(t, "usage_by_moon", out)
	_, out, _ = run(env, "usage", "--by", "group")
	golden(t, "usage_by_group", out)
	_, out, _ = run(env, "usage", "--by", "channel", "--since", "2026-12-02")
	if !strings.Contains(out, "no token usage recorded yet") {
		t.Errorf("since filter:\n%s", out)
	}
}

func TestUsageJSONAndErrors(t *testing.T) {
	env := usageEnv(t)
	_, out, _ := run(env, "usage", "--json", "--by", "channel")
	var rows []struct {
		Name string `json:"name"`
		In   int    `json:"in"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 || rows[0].Name != "#frontend" || rows[0].In != 30 {
		t.Fatalf("json %v: %s", err, out)
	}
	for _, args := range [][]string{{"usage", "--by", "day"}, {"usage", "--since", "soon"}} {
		if code, _, _ := run(env, args...); code != ExitInvalid {
			t.Errorf("%v: exit %d, want %d", args, code, ExitInvalid)
		}
	}
	empty := claudeEnv(t, "connected")
	empty.Cwd, empty.DataDir = t.TempDir(), t.TempDir()
	if code, out, _ := run(empty, "usage"); code != ExitOK || !strings.Contains(out, "no token usage recorded yet") {
		t.Errorf("empty: %d %q", code, out)
	}
}
