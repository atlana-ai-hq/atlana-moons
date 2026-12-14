package moonspec

import (
	"strings"
	"testing"
)

// US-33: `workers:` in moons.yaml; host and repo can't read as options.
func TestWorkers(t *testing.T) {
	for _, c := range []struct {
		name, workers, field string
		hosts                []string
	}{
		{"two", "- {host: build-box, repo: origin}\n  - {host: ci@10.0.0.7, repo: upstream}", "", []string{"build-box", "ci@10.0.0.7"}},
		{"option host", "- {host: -oProxyCommand=x, repo: origin}", "workers", nil},
		{"option repo", "- {host: box, repo: --upload-pack=x}", "workers", nil},
		{"shell host", "- {host: 'box;rm', repo: origin}", "workers", nil},
		{"twice", "- {host: box, repo: origin}\n  - {host: box, repo: other}", "workers.1.host", []string{"box"}},
		{"missing repo", "- {host: box}", "workers", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, map[string]string{"moons.yaml": "apiVersion: moons/v1\nworkers:\n  " + c.workers + "\n"})
			res := load(t, Root{dir, SourceProject})
			if c.field == "" && !res.OK() {
				t.Fatalf("issues %v", res.Issues)
			}
			if c.field != "" && !strings.Contains(issues(res), c.field) {
				t.Errorf("want an issue at %s, got %+v", c.field, res.Issues)
			}
			var hosts []string
			for _, w := range res.Settings.Workers {
				hosts = append(hosts, w.Host)
			}
			if strings.Join(hosts, ",") != strings.Join(c.hosts, ",") {
				t.Errorf("workers %v, want %v", hosts, c.hosts)
			}
		})
	}
}

func issues(res *Result) string {
	var b strings.Builder
	for _, is := range res.Issues {
		b.WriteString(is.Field + " ")
	}
	return b.String()
}

// A project worker overrides a global one of the same host.
func TestWorkersProjectWins(t *testing.T) {
	global, project := t.TempDir(), t.TempDir()
	write(t, global, map[string]string{"moons.yaml": "apiVersion: moons/v1\nworkers:\n  - {host: box, repo: origin}\n  - {host: other, repo: origin}\n"})
	write(t, project, map[string]string{"moons.yaml": "apiVersion: moons/v1\nworkers:\n  - {host: box, repo: upstream}\n"})
	res := load(t, Root{global, SourceGlobal}, Root{project, SourceProject})
	w, ok := res.Settings.Worker("box")
	if !ok || w.Repo != "upstream" {
		t.Errorf("box: %+v %v", w, ok)
	}
	if _, ok := res.Settings.Worker("other"); !ok {
		t.Error("the global worker is gone")
	}
}
