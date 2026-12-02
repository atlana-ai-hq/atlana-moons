package i18n

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestDetect(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want Lang
	}{
		{nil, English},
		{map[string]string{"LANG": "pt_BR.UTF-8"}, Portuguese},
		{map[string]string{"LANG": "en_US.UTF-8"}, English},
		{map[string]string{"LC_ALL": "C", "LANG": "pt_PT.UTF-8"}, Portuguese},
		{map[string]string{"LC_ALL": "en_US.UTF-8", "LANG": "pt_BR.UTF-8"}, English},
		{map[string]string{"MOONS_LANG": "en", "LC_ALL": "pt_BR.UTF-8"}, English},
		{map[string]string{"MOONS_LANG": "pt-BR"}, Portuguese},
	}
	for _, c := range cases {
		if got := Detect(func(k string) string { return c.env[k] }); got != c.want {
			t.Errorf("Detect(%v) = %s, want %s", c.env, got, c.want)
		}
	}
}

func TestTranslate(t *testing.T) {
	t.Cleanup(func() { Set(English) })
	Set(Portuguese)
	if got := Sprintf("unknown command %q", "x"); got != `comando desconhecido "x"` {
		t.Errorf("got %q", got)
	}
	if got := T("a message nobody translated"); got != "a message nobody translated" {
		t.Errorf("missing entries must fall back to English, got %q", got)
	}
	err := Sentinel("invalid usage")
	if err.Error() != "uso inválido" {
		t.Errorf("sentinel = %q", err.Error())
	}
	Set(English)
	if err.Error() != "invalid usage" {
		t.Errorf("sentinel must follow the current language, got %q", err.Error())
	}
}

// callRE finds messages the code translates through the i18n functions.
var callRE = regexp.MustCompile(`\bi18n\.(?:T|Sprintf|Errorf|New|Sentinel)\(\s*("(?:[^"\\]|\\.)*")`)

func TestCatalogCoversCode(t *testing.T) {
	root := filepath.Join("..", "..")
	seen := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "dist" || d.Name() == "i18n") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range callRE.FindAllStringSubmatch(string(src), -1) {
			msg, err := strconv.Unquote(m[1])
			if err != nil {
				t.Errorf("%s: can't unquote %s", path, m[1])
				continue
			}
			seen++
			if _, ok := ptBR[msg]; !ok {
				t.Errorf("%s: no pt-BR translation for %q", path, msg)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 10 {
		t.Fatalf("found only %d messages; is the pattern still right?", seen)
	}
}

var verbRE = regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z%]`)

func TestCatalogKeepsVerbs(t *testing.T) {
	for en, pt := range ptBR {
		a, b := verbRE.FindAllString(en, -1), verbRE.FindAllString(pt, -1)
		if strings.Join(a, " ") != strings.Join(b, " ") {
			t.Errorf("format verbs differ:\n en %q %v\n pt %q %v", en, a, pt, b)
		}
	}
}
