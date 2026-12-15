package moonspec

import (
	"strings"
	"testing"
	"time"
)

// US-35: remote: in the project's moons.yaml only; merge needs pr.
func TestRemote(t *testing.T) {
	for _, c := range []struct {
		name, remote, field string
	}{
		{"pr", "{pr: true}", ""},
		{"merge on green", "{pr: true, merge: on_green, repo: upstream, base: develop, wait: 30m}", ""},
		{"merge without pr", "{merge: on_green}", "remote.merge"},
		{"bad merge", "{pr: true, merge: always}", "remote"},
		{"option repo", "{pr: true, repo: --mirror}", "remote.repo"},
		{"short wait", "{pr: true, merge: on_green, wait: 1m}", "remote.wait"},
		{"long wait", "{pr: true, merge: on_green, wait: 48h}", "remote.wait"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, map[string]string{"moons.yaml": "apiVersion: moons/v1\nremote: " + c.remote + "\n"})
			res := load(t, Root{dir, SourceProject})
			if c.field == "" {
				if !res.OK() || res.Settings.Remote == nil || !res.Settings.Remote.PR {
					t.Fatalf("issues %v, remote %+v", res.Issues, res.Settings.Remote)
				}
				return
			}
			if !strings.Contains(issues(res), c.field) || res.Settings.Remote != nil {
				t.Errorf("want an issue at %s and no remote, got %+v %+v", c.field, res.Issues, res.Settings.Remote)
			}
		})
	}
}

// A global remote: is refused: one project's setting never reaches another.
func TestRemoteGlobalRefused(t *testing.T) {
	global, project := t.TempDir(), t.TempDir()
	write(t, global, map[string]string{"moons.yaml": "apiVersion: moons/v1\nremote: {pr: true, merge: on_green}\n"})
	write(t, project, map[string]string{"moons.yaml": "apiVersion: moons/v1\n"})
	res := load(t, Root{global, SourceGlobal}, Root{project, SourceProject})
	if res.Settings.Remote != nil || !strings.Contains(issues(res), "remote") {
		t.Errorf("remote %+v issues %+v", res.Settings.Remote, res.Issues)
	}
}

func TestRemoteDefaults(t *testing.T) {
	r := Remote{PR: true}
	if r.RemoteRepo() != "origin" || r.WaitFor() != 2*time.Hour || r.MergeOn() {
		t.Errorf("%s %s %v", r.RemoteRepo(), r.WaitFor(), r.MergeOn())
	}
}
