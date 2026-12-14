package moonspec

import (
	"strings"
	"testing"
)

// US-36: `watch:` in moons.yaml names the worker that fixes a rule's alert.

func TestWatchFix(t *testing.T) {
	moons := map[string]string{
		"moons/dev/moon.yaml":    moon("moon-dev", "role: worker\naccess: write\n"),
		"moons/plain/moon.yaml":  moon("moon-plain", "access: ask\n"),
		"moons/read/moon.yaml":   moon("moon-read", "role: worker\naccess: read\n"),
		"moons/watch/moon.yaml":  moon("moon-watch", "role: watcher\n"),
		"moons/review/moon.yaml": moon("moon-review", "role: docs\naccess: read\n"),
	}
	for _, c := range []struct {
		name, watch, field, text string
	}{
		{"worker", "test_fail: {fix: {moon: moon-dev, max: 2}}", "", ""},
		{"no role, may change files", "dangerous_cmd: {fix: {moon: moon-plain}}", "", ""},
		{"secret rule", "secret_leak: {fix: {moon: moon-dev}}", "watch.secret_leak.fix", "pauses the moon"},
		{"watcher fixes", "test_fail: {fix: {moon: moon-watch}}", "watch.test_fail.fix", "can't fix"},
		{"read-only worker", "test_fail: {fix: {moon: moon-read}}", "watch.test_fail.fix", "can't fix"},
		{"read-only custom role", "test_fail: {fix: {moon: moon-review}}", "watch.test_fail.fix", "can't fix"},
		{"unknown moon", "test_fail: {fix: {moon: moon-nope}}", "watch.test_fail.fix", "no moon named"},
		{"unknown rule", "made_up: {fix: {moon: moon-dev}}", "watch", ""},
		{"max out of range", "test_fail: {fix: {moon: moon-dev, max: 0}}", "watch.test_fail.fix.max", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{"moons.yaml": "apiVersion: moons/v1\nroles:\n  docs: {base: worker, read_only: true}\nwatch:\n  " + c.watch + "\n"}
			for k, v := range moons {
				files[k] = v
			}
			write(t, dir, files)
			res := load(t, Root{dir, SourceProject})
			if c.field == "" {
				if !res.OK() {
					t.Fatalf("issues %v", res.Issues)
				}
				return
			}
			found := false
			for _, is := range res.Issues {
				found = found || strings.HasPrefix(is.Field, c.field) && strings.Contains(is.Message, c.text)
			}
			if !found {
				t.Errorf("want an issue at %s with %q, got %+v", c.field, c.text, res.Issues)
			}
			for rule, w := range res.Settings.Watch {
				if w.Fix != nil {
					t.Errorf("refused fix of %s kept", rule)
				}
			}
		})
	}
}

func TestWatchFixLimit(t *testing.T) {
	if (Fix{}).Limit() != 1 || (Fix{Max: 3}).Limit() != 3 {
		t.Error("limit")
	}
}
