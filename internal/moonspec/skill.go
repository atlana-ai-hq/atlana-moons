package moonspec

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// SKILL.md checks ported from Atlana (atlana/internal/manifest/skill.go), which
// follow the Agent Skills specification (https://agentskills.io/specification).
// Atlana keeps them in an internal package, so moons carries this small copy;
// keep the two in step.

const (
	maxSkillName = 64
	maxSkillDesc = 1024
)

var skillNameRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// frontmatter extracts the YAML block between the "---" delimiters.
func frontmatter(content []byte) ([]byte, error) {
	content = bytes.TrimPrefix(content, []byte("\ufeff"))
	content = bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n"))
	if !bytes.HasPrefix(content, []byte("---\n")) {
		return nil, i18n.New("SKILL.md must start with YAML frontmatter (---)")
	}
	rest := content[4:]
	end := bytes.Index(rest, []byte("\n---"))
	if end < 0 {
		return nil, i18n.New("frontmatter without the closing delimiter (---)")
	}
	if after := rest[end+4:]; len(after) > 0 && after[0] != '\n' {
		return nil, i18n.New("malformed closing delimiter of the frontmatter")
	}
	return rest[:end], nil
}

// validateSkill checks skillDir/SKILL.md and returns its problems as messages.
func validateSkill(skillDir string) []string {
	var out []string
	raw, err := os.ReadFile(filepath.Join(skillDir, "SKILL.md"))
	if err != nil {
		return []string{i18n.Sprintf("SKILL.md not found in %s", skillDir)}
	}
	fm, err := frontmatter(raw)
	if err != nil {
		return []string{err.Error()}
	}
	var meta map[string]any
	if err := yaml.Unmarshal(fm, &meta); err != nil {
		return []string{i18n.Sprintf("invalid YAML frontmatter: %v", err)}
	}
	name, ok := meta["name"].(string)
	switch {
	case !ok || name == "":
		out = append(out, i18n.T("required field `name` is missing or isn't text"))
	case len(name) > maxSkillName || !skillNameRE.MatchString(name):
		out = append(out, i18n.Sprintf("invalid `name` %q: use 1-%d characters a-z, 0-9 and hyphen", name, maxSkillName))
	case name != filepath.Base(skillDir):
		out = append(out, i18n.Sprintf("`name` %q must match the directory name %q", name, filepath.Base(skillDir)))
	}
	desc, ok := meta["description"].(string)
	switch {
	case !ok || desc == "":
		out = append(out, i18n.T("required field `description` is missing or empty"))
	case utf8.RuneCountInString(desc) > maxSkillDesc:
		out = append(out, i18n.Sprintf("`description` has %d characters (maximum %d)", utf8.RuneCountInString(desc), maxSkillDesc))
	}
	return out
}

// ValidateSkill checks a skill folder (its SKILL.md) the way moon skills are
// checked; it returns the problems found.
func ValidateSkill(dir string) []string { return validateSkill(dir) }
