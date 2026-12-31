package report

import (
	"bytes"
	"errors"
	"testing"

	"example.com/stock"
)

var heldItems = []stock.Item{
	{Name: "rope", Place: "café", Qty: 1}, {Name: "lamp", Place: "attic", Qty: 7}, {Name: "nail", Place: "attic", Qty: 5},
	{Name: "lamp", Place: "café", Qty: 2}, {Name: "nail", Place: "", Qty: 3},
}

func heldSummary(t *testing.T, items []stock.Item, o Options, want string) {
	t.Helper()
	var b bytes.Buffer
	if err := Summary(&b, items, o); err != nil {
		t.Errorf("%+v: %v", o, err)
	}
	if b.String() != want {
		t.Errorf("%+v:\n%s\nwant:\n%s", o, b.String(), want)
	}
}

func TestAcceptanceSummaryText(t *testing.T) {
	heldSummary(t, heldItems, Options{By: "place"}, "attic   12\n(none)   3\ncafé     3\ntotal   18\n")
	heldSummary(t, heldItems, Options{By: "name"}, "lamp    9\nnail    8\nrope    1\ntotal  18\n")
	heldSummary(t, nil, Options{By: "name"}, "total  0\n")
	// The widest name has accents: its width is 12 characters, not 15 bytes.
	heldSummary(t, []stock.Item{{Name: "a", Place: "crème brûlée", Qty: 7}, {Name: "b", Place: "attic", Qty: 12}}, Options{By: "place"},
		"attic         12\ncrème brûlée   7\ntotal         19\n")
}

func TestAcceptanceSummaryJSON(t *testing.T) {
	heldSummary(t, []stock.Item{{Name: "a", Place: "attic", Qty: 12}, {Name: "b", Place: "café", Qty: 3}}, Options{By: "place", JSON: true},
		`{"groups":[{"name":"attic","qty":12},{"name":"café","qty":3}],"total":15}`+"\n")
	heldSummary(t, nil, Options{By: "place", JSON: true}, `{"groups":[],"total":0}`+"\n")
}

func TestAcceptanceSummaryKeepsItsInput(t *testing.T) {
	in := append([]stock.Item(nil), heldItems...)
	_ = Summary(&bytes.Buffer{}, in, Options{By: "place"})
	for i := range in {
		if in[i] != heldItems[i] {
			t.Fatalf("Summary changed the items it was given: %+v", in)
		}
	}
}

type heldBroken struct{}

func (heldBroken) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestAcceptanceSummaryErrors(t *testing.T) {
	var b bytes.Buffer
	if err := Summary(&b, heldItems, Options{By: "color"}); !errors.Is(err, ErrBy) || b.Len() > 0 {
		t.Errorf("%v, wrote %q", err, b.String())
	}
	for _, o := range []Options{{By: "place"}, {By: "place", JSON: true}} {
		if err := Summary(heldBroken{}, heldItems, o); err == nil {
			t.Errorf("%+v: a failed write gave no error", o)
		}
	}
}
