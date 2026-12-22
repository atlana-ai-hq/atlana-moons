package moonspec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// US-49: tasks.max_running in moons.yaml; a project root overrides a global one.
func TestTasksSetting(t *testing.T) {
	for body, want := range map[string]int{
		"apiVersion: moons/v1\ntasks:\n  max_running: 3\n": 3,
		"apiVersion: moons/v1\n":                           0,
	} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "moons.yaml"), []byte(body), 0o644)
		res, err := Load([]Root{{Dir: dir}})
		if err != nil || !res.OK() || res.Settings.Tasks.MaxRunning != want {
			t.Errorf("%q: %v %+v %v", body, err, res.Settings.Tasks, res.Issues)
		}
	}
	for _, bad := range []string{"0", "-1", "2.5", "many", "101"} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "moons.yaml"), []byte("apiVersion: moons/v1\ntasks:\n  max_running: "+bad+"\n"), 0o644)
		res, _ := Load([]Root{{Dir: dir}})
		if res.OK() {
			t.Errorf("max_running %s accepted", bad)
		} else if len(res.Issues) > 0 && !strings.Contains(res.Issues[0].Field+res.Issues[0].Message, "max_running") {
			t.Errorf("%s: issue %+v", bad, res.Issues[0])
		}
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "moons.yaml"), []byte("apiVersion: moons/v1\ntasks:\n  goal_budget: 200000\n"), 0o644)
	if res, _ := Load([]Root{{Dir: dir}}); !res.OK() || res.Settings.Tasks.GoalBudget != 200000 {
		t.Errorf("goal_budget: %+v %v", res.Settings.Tasks, res.Issues)
	}
	os.WriteFile(filepath.Join(dir, "moons.yaml"), []byte("apiVersion: moons/v1\ntasks:\n  goal_budget: 500\n"), 0o644)
	if res, _ := Load([]Root{{Dir: dir}}); res.OK() {
		t.Error("goal_budget 500 accepted")
	}
	global, project := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(global, "moons.yaml"), []byte("apiVersion: moons/v1\ntasks:\n  max_running: 5\n"), 0o644)
	os.WriteFile(filepath.Join(project, "moons.yaml"), []byte("apiVersion: moons/v1\ntasks:\n  max_running: 2\n"), 0o644)
	if res, _ := Load([]Root{{Dir: global}, {Dir: project}}); res.Settings.Tasks.MaxRunning != 2 {
		t.Errorf("project root: %+v", res.Settings.Tasks)
	}
}

// Deterministic-first US-6: tasks.context is history (the default) or
// manifest; a project root overrides a global one.
func TestTaskContextSetting(t *testing.T) {
	for body, want := range map[string]string{
		"apiVersion: moons/v1\ntasks:\n  context: manifest\n": TaskContextManifest,
		"apiVersion: moons/v1\ntasks:\n  context: history\n":  TaskContextHistory,
		"apiVersion: moons/v1\n":                              "",
	} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "moons.yaml"), []byte(body), 0o644)
		if res, err := Load([]Root{{Dir: dir}}); err != nil || !res.OK() || res.Settings.Tasks.Context != want {
			t.Errorf("%q: %v %+v %v", body, err, res.Settings.Tasks, res.Issues)
		}
	}
	for _, bad := range []string{"full", "Manifest", "1"} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "moons.yaml"), []byte("apiVersion: moons/v1\ntasks:\n  context: "+bad+"\n"), 0o644)
		if res, _ := Load([]Root{{Dir: dir}}); res.OK() {
			t.Errorf("context %s accepted", bad)
		}
	}
	global, project := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(global, "moons.yaml"), []byte("apiVersion: moons/v1\ntasks:\n  context: manifest\n"), 0o644)
	os.WriteFile(filepath.Join(project, "moons.yaml"), []byte("apiVersion: moons/v1\ntasks:\n  context: history\n"), 0o644)
	if res, _ := Load([]Root{{Dir: global}, {Dir: project}}); res.Settings.Tasks.Context != TaskContextHistory {
		t.Errorf("project root: %+v", res.Settings.Tasks)
	}
}

// Deterministic-first US-5: ops.mcp is off unless set; a project's false
// overrides a global true.
func TestOpsSetting(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "moons.yaml"), []byte("apiVersion: moons/v1\n"), 0o644)
	if res, _ := Load([]Root{{Dir: dir}}); !res.OK() || res.Settings.Ops.MCPOn() {
		t.Errorf("default: %+v", res.Settings.Ops)
	}
	os.WriteFile(filepath.Join(dir, "moons.yaml"), []byte("apiVersion: moons/v1\nops: {mcp: true}\n"), 0o644)
	if res, _ := Load([]Root{{Dir: dir}}); !res.OK() || !res.Settings.Ops.MCPOn() {
		t.Errorf("on: %+v %v", res.Settings.Ops, res.Issues)
	}
	os.WriteFile(filepath.Join(dir, "moons.yaml"), []byte("apiVersion: moons/v1\nops: {mcp: yes please}\n"), 0o644)
	if res, _ := Load([]Root{{Dir: dir}}); res.OK() {
		t.Error("a non-boolean accepted")
	}
	global, project := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(global, "moons.yaml"), []byte("apiVersion: moons/v1\nops: {mcp: true}\n"), 0o644)
	os.WriteFile(filepath.Join(project, "moons.yaml"), []byte("apiVersion: moons/v1\nops: {mcp: false}\n"), 0o644)
	if res, _ := Load([]Root{{Dir: global}, {Dir: project}}); res.Settings.Ops.MCPOn() {
		t.Error("the project's false didn't override the global true")
	}
}
