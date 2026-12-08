package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestMemoryStatus(t *testing.T) {
	env := claudeEnv(t, "connected")
	env.Cwd = t.TempDir()
	local := "apiVersion: moons/v1\nname: loc\nprovider: local\nendpoint: http://127.0.0.1:11434/v1\nmodel: qwen3:8b\ncontext:\n  max_tokens: 60000\ngoals:\n  purpose: p\n  tasks: [t]\nmemory:\n  mode: isolated\n  read_from: [shared]\n"
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/cl/moon.yaml":  moonFile("cl", "sonnet") + "memory:\n  mode: shared\n",
		"moons/off/moon.yaml": moonFile("off", "sonnet"),
		"moons/loc/moon.yaml": local,
	})
	code, js, errOut := run(env, "memory", "--json")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var rows []map[string]string
	if err := json.Unmarshal([]byte(js), &rows); err != nil {
		t.Fatalf("%v: %s", err, js)
	}
	got := map[string]string{}
	for _, r := range rows {
		got[r["name"]] = r["mode"] + " " + r["write"] + " " + r["read"] + " " + r["via"]
	}
	want := map[string]string{
		"cl":  "shared shared shared tools",
		"off": "off   -",
		"loc": "isolated moon:loc moon:loc,shared recall",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	_, out, _ := run(env, "memory")
	if !strings.Contains(out, "VIA") || !strings.Contains(out, "moon:loc, shared") {
		t.Errorf("table: %s", out)
	}
}
