package sources

import (
	"bytes"
	"errors"
	"testing"
)

// Audit run 2 (rv-extract): entries outside `only` were inflated to be
// skipped but not counted, so a huge skipped entry cost CPU for free.
func TestExtractCountsSkippedEntries(t *testing.T) {
	tb := tarball(t, file{name: "r-1/other/big", body: "1234567890"}, file{name: "r-1/top", body: "12345"},
		file{name: "r-1/want/a", body: "12345"})
	if err := extract(bytes.NewReader(tb), t.TempDir(), "want", limits{bytes: 19, entries: 10}); !errors.Is(err, errTooBig) {
		t.Errorf("skipped entries over the budget: %v", err)
	}
	if err := extract(bytes.NewReader(tb), t.TempDir(), "want", limits{bytes: 20, entries: 10}); err != nil {
		t.Errorf("exactly the budget: %v", err)
	}
}
