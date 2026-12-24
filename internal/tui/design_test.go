package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// checkBlock fails unless every row is w cells wide and there are h rows.
func checkBlock(t *testing.T, rows []string, w, h int) {
	t.Helper()
	if len(rows) != h {
		t.Fatalf("%d rows, want %d:\n%s", len(rows), h, strings.Join(rows, "\n"))
	}
	for i, r := range rows {
		if got := ansi.StringWidth(r); got != w {
			t.Errorf("row %d is %d cells, want %d: %q", i, got, w, ansi.Strip(r))
		}
	}
}

func TestPanesKeepTheirSize(t *testing.T) {
	lines := []string{"plain", strings.Repeat("long ", 40), "revisão · ação", "日本語のとても長いテキストです日本語", "👩‍🚀 crew", toned(toneCritical, "red text that is cut somewhere here")}
	for _, w := range []int{4, 9, 20, 45} {
		for _, h := range []int{2, 5, 12} {
			checkBlock(t, pane("日本 title", lines, w, h, true), w, h)
		}
	}
	checkBlock(t, beside(pane("a", lines, 20, 6, false), pane("b", lines, 31, 6, true)), 51, 6)
}

func TestModalOverKeepsTheRest(t *testing.T) {
	body := make([]string, 9)
	for i := range body {
		body[i] = "日本語" + strings.Repeat(".", 31) + "end"
	}
	out := over(body, pane("Help", []string{"x"}, 21, 5, true), 40)
	checkBlock(t, out, 40, 9)
	if got := ansi.Strip(out[4]); !strings.HasPrefix(got, "日本語") || !strings.HasSuffix(got, "end") {
		t.Errorf("row %q", got)
	}
	if ansi.Strip(out[0]) != ansi.Strip(body[0]) {
		t.Errorf("a row outside the box changed: %q", out[0])
	}
	// A box taller than the screen is cut, not a crash.
	checkBlock(t, over(body[:3], pane("Help", nil, 20, 5, true), 40), 40, 3)
}

// Every tone, a selected row and the pane with the focus read without colour.
func TestDesignReadsWithoutColour(t *testing.T) {
	seen := map[string]bool{}
	for _, n := range []tone{toneIdle, toneActive, toneDone, toneDecision, toneCritical, toneUnknown} {
		if seen[n.mark()] || ansi.StringWidth(n.mark()) != 1 {
			t.Errorf("mark %q is shared or not one cell", n.mark())
		}
		seen[n.mark()] = true
	}
	if a, b := ansi.Strip(listRow("x", true, true, 9)), ansi.Strip(listRow("x", false, true, 9)); a == b {
		t.Error("the selected row looks like the others")
	}
	if a, b := ansi.Strip(pane("x", nil, 12, 3, true)[0]), ansi.Strip(pane("x", nil, 12, 3, false)[0]); a == b {
		t.Error("the pane with the focus looks like the others")
	}
}

func TestASCIILines(t *testing.T) {
	var b strings.Builder
	for _, n := range []tone{toneIdle, toneActive, toneDone, toneDecision, toneCritical, toneUnknown} {
		b.WriteString(n.mark())
	}
	rows := append(pane("Title", []string{listRow(strings.Repeat("long ", 9), true, true, 18)}, 20, 4, true), b.String()+" · ← → ↑ ↓ ▸ ▾")
	for _, r := range rows {
		got := asciiLines.Replace(ansi.Strip(r))
		if ansi.StringWidth(got) != ansi.StringWidth(r) {
			t.Errorf("width changed: %q", got)
		}
		for _, c := range got {
			if c > 126 {
				t.Errorf("%q in %q", c, got)
			}
		}
	}
}

func TestWindowAndReveal(t *testing.T) {
	lines := strings.Split("a b c d e", " ")
	for _, tc := range []struct {
		top, h  int
		want    string
		wantTop int
	}{{0, 2, "ab", 0}, {9, 2, "de", 3}, {-4, 3, "abc", 0}, {2, 9, "abcde", 0}, {1, 0, "", 1}, {9, -2, "", 5}} {
		got, top := window(lines, tc.top, tc.h)
		if strings.Join(got, "") != tc.want || top != tc.wantTop {
			t.Errorf("window(%d, %d) = %v, %d", tc.top, tc.h, got, top)
		}
	}
	for _, tc := range [][4]int{{0, 0, 3, 0}, {0, 4, 3, 2}, {3, 1, 3, 1}, {1, 2, 3, 1}} {
		if got := reveal(tc[0], tc[1], tc[2]); got != tc[3] {
			t.Errorf("reveal(%d, %d, %d) = %d, want %d", tc[0], tc[1], tc[2], got, tc[3])
		}
	}
}

func TestLayersFitTheAgreedSizes(t *testing.T) {
	for _, tc := range []struct {
		w, h              int // the terminal; the body has two rows less
		inspector, drawer bool
	}{{80, 24, false, false}, {120, 40, true, true}, {160, 48, true, true}, {100, 30, false, true}, {160, 24, true, false}} {
		if _, ok := inspectorSize(tc.w); ok != tc.inspector {
			t.Errorf("%dx%d: inspector beside = %v", tc.w, tc.h, ok)
		}
		if _, ok := drawerSize(tc.w, tc.h-2); ok != tc.drawer {
			t.Errorf("%dx%d: drawer under = %v", tc.w, tc.h, ok)
		}
	}
}
