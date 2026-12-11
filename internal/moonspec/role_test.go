package moonspec

import "testing"

func TestRoles(t *testing.T) {
	for _, c := range []struct {
		extra string
		want  Role
	}{
		{"", RoleWorker},
		{"role: worker\n", RoleWorker},
		{"role: orchestrator\n", RoleOrchestrator},
		{"role: watcher\n", RoleWatcher},
		{"lead: true\n", RoleWorker}, // lead and role are independent
		{"lead: true\nrole: watcher\n", RoleWatcher},
	} {
		dir := t.TempDir()
		write(t, dir, map[string]string{"moons/a/moon.yaml": moon("moon-a", c.extra)})
		res := load(t, Root{dir, SourceProject})
		if !res.OK() || len(res.Moons) != 1 {
			t.Errorf("%q: issues %v", c.extra, res.Issues)
			continue
		}
		if got := res.Moons[0].Moon.EffectiveRole(); got != c.want {
			t.Errorf("%q: role %q, want %q", c.extra, got, c.want)
		}
	}
}

func TestInvalidRole(t *testing.T) {
	for _, extra := range []string{"role: boss\n", "role: Worker\n", "role: \"\"\n", "role:\n", "role: [worker]\n", "role: 1\n"} {
		dir := t.TempDir()
		write(t, dir, map[string]string{"moons/a/moon.yaml": moon("moon-a", extra)})
		res := load(t, Root{dir, SourceProject})
		if len(res.Issues) != 1 || res.Issues[0].Field != "role" || res.Issues[0].Code != CodeInvalidRole {
			t.Errorf("%q: want one %s issue, got %+v", extra, CodeInvalidRole, res.Issues)
		}
		if len(res.Moons) == 1 && res.Moons[0].Valid {
			t.Errorf("%q: moon is marked valid", extra)
		}
	}
	if got := (Moon{Role: "boss"}).EffectiveRole(); got != "boss" {
		t.Errorf("an invalid role became %q", got)
	}
}

func TestWriteKeepsRole(t *testing.T) {
	root := t.TempDir()
	m := newMoon("moon-a")
	m.Channels = nil
	m.Role = RoleOrchestrator
	if _, err := Write(root, m, nil, false); err != nil {
		t.Fatal(err)
	}
	res := load(t, Root{root, SourceProject})
	if !res.OK() || res.Moons[0].Moon.Role != RoleOrchestrator {
		t.Errorf("issues %v moons %+v", res.Issues, res.Moons)
	}
}
