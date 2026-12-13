package sources

import (
	"os"
	"path/filepath"
	"regexp"

	"gopkg.in/yaml.v3"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// MoonRole is a downloaded moon's name and the role its file sets ("" for
// none) (US-32), with its access (US-37).
type MoonRole struct{ Name, Role, Access string }

// MoonRoles reads the role of every moon in f, before it is installed.
func MoonRoles(f *Fetched) []MoonRole {
	var out []MoonRole
	for _, d := range moonDirs(f.Dir) {
		var m struct{ Name, Role, Access string }
		b, err := os.ReadFile(filepath.Join(d, "moon.yaml"))
		if err != nil || yaml.Unmarshal(b, &m) != nil {
			continue // InstallMoons reports it
		}
		out = append(out, MoonRole{m.Name, m.Role, m.Access})
	}
	return out
}

var (
	roleLine     = regexp.MustCompile(`(?m)^role:[^\n]*\n`)
	providerLine = regexp.MustCompile(`(?m)^provider:[^\n]*\n`)
)

// SetRole sets role in every downloaded moon.yaml of f, before it is
// installed. Only the role line changes, so the file keeps its comments and
// layout; InstallMoons validates the result.
func SetRole(f *Fetched, role moonspec.Role) error {
	switch role {
	case moonspec.RoleWorker, moonspec.RoleOrchestrator, moonspec.RoleWatcher:
	default:
		return i18n.Errorf("%s: --role is worker, orchestrator or watcher", moonspec.CodeInvalidRole)
	}
	line := []byte("role: " + string(role) + "\n")
	for _, d := range moonDirs(f.Dir) {
		file := filepath.Join(d, "moon.yaml")
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		switch n := len(roleLine.FindAllIndex(b, -1)); {
		case n == 1:
			b = roleLine.ReplaceAll(b, line)
		case n == 0 && providerLine.Match(b):
			loc := providerLine.FindIndex(b)
			b = append(b[:loc[1]:loc[1]], append(line, b[loc[1]:]...)...)
		default:
			return i18n.Errorf("can't set the role in %s: change its role line by hand", relTo(f.Root, file))
		}
		var m struct{ Role string }
		if err := yaml.Unmarshal(b, &m); err != nil || m.Role != string(role) {
			return i18n.Errorf("can't set the role in %s: change its role line by hand", relTo(f.Root, file))
		}
		if err := os.WriteFile(file, b, 0o644); err != nil {
			return err
		}
	}
	return nil
}
