package cli

import (
	"bytes"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// --ui picks the view for this run; the classic one is the default.
func TestUIFlag(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		mission bool
		code    int
		says    string
	}{
		{nil, false, ExitOK, ""},
		{[]string{"--ui", "classic"}, false, ExitOK, ""},
		{[]string{"--ui", "mission"}, true, ExitOK, ""},
		{[]string{"--ui", "fancy"}, false, ExitInvalid, "unknown view"},
		{[]string{"--ui", "mission", "ls"}, false, ExitInvalid, "--ui works with moons and moons attach, not ls"},
		{[]string{"attach", "--ui", "fancy"}, false, ExitInvalid, "unknown view"},
	} {
		var o, e bytes.Buffer
		screen := ""
		a := &App{Stdout: &o, Stderr: &e, Env: tuiEnv(t), RunProgram: func(m tea.Model) error { screen = m.View().Content; return nil }}
		if code := a.Run(tc.args); code != tc.code {
			t.Errorf("%v: exit %d: %s", tc.args, code, e.String())
		}
		if got := strings.Contains(screen, "MOONS"); got != tc.mission {
			t.Errorf("%v: mission view = %v", tc.args, got)
		}
		if !strings.Contains(e.String(), tc.says) {
			t.Errorf("%v: stderr %q", tc.args, e.String())
		}
	}
}

func TestASCIIOnly(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want bool
	}{
		{nil, false},
		{map[string]string{"LANG": "pt_BR.UTF-8"}, false},
		{map[string]string{"LC_CTYPE": "en_US.utf8", "LANG": "C"}, false},
		{map[string]string{"LC_ALL": "C", "LANG": "en_US.UTF-8"}, true},
		{map[string]string{"LANG": "en_US.ISO8859-1"}, true},
	} {
		a := &App{Env: Env{Getenv: func(k string) string { return tc.env[k] }}}
		if got := a.asciiOnly(); got != tc.want {
			t.Errorf("%v: %v", tc.env, got)
		}
	}
	if (&App{}).asciiOnly() {
		t.Error("no environment: assume UTF-8")
	}
}
