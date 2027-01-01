package csvin

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"example.com/stock"
)

func heldImport(t *testing.T, in string, items []stock.Item, lines ...int) {
	t.Helper()
	res, err := Import(strings.NewReader(in))
	if err != nil {
		t.Errorf("%q: %v", in, err)
		return
	}
	if len(res.Items)+len(items) > 0 && !reflect.DeepEqual(res.Items, items) {
		t.Errorf("%q: items %+v, want %+v", in, res.Items, items)
	}
	var got []int
	for _, p := range res.Problems {
		got = append(got, p.Line)
		if p.Reason == "" {
			t.Errorf("%q: a problem without a reason", in)
		}
	}
	if len(got)+len(lines) > 0 && !reflect.DeepEqual(got, lines) {
		t.Errorf("%q: problems on lines %v, want %v", in, got, lines)
	}
}

func TestAcceptanceImportColumns(t *testing.T) {
	lamp := []stock.Item{{Name: "lamp", Place: "attic", Qty: 3}}
	heldImport(t, "name,place,qty\nlamp,attic,3\n", lamp)
	heldImport(t, "Qty; NAME ;note;Place\n 3 ; lamp ;old; attic \n", lamp)
	heldImport(t, "\ufeffname,place,qty\nlamp,attic,3", lamp)
	heldImport(t, "name;place;qty\n\"lamp, big; red\";;0\n", []stock.Item{{Name: "lamp, big; red"}})
	heldImport(t, "name,place,qty\n", nil)
}

func TestAcceptanceImportHeader(t *testing.T) {
	for _, in := range []string{"", "name,qty\nlamp,3\n", "lamp,attic,3\n"} {
		if _, err := Import(strings.NewReader(in)); !errors.Is(err, ErrHeader) {
			t.Errorf("%q: %v", in, err)
		}
	}
}

func TestAcceptanceImportProblems(t *testing.T) {
	heldImport(t, "name,place,qty\nlamp,attic,3\nrope,shed\n,shed,1\nnail,shed,-1\nnail,shed,1.5\nnail,shed,2\n",
		[]stock.Item{{Name: "lamp", Place: "attic", Qty: 3}, {Name: "nail", Place: "shed", Qty: 2}}, 3, 4, 5, 6)
	// A quoted field may hold a line break: the row's line is where it starts.
	heldImport(t, "name,place,qty\n\"big\nlamp\",attic,1\nrope,shed,x\n",
		[]stock.Item{{Name: "big\nlamp", Place: "attic", Qty: 1}}, 4)
	if _, err := Import(strings.NewReader("name,place,qty\n\"lamp,attic,3\n")); err == nil {
		t.Error("a quote that never closes was accepted")
	}
}

func TestAcceptanceImportAddsRepeats(t *testing.T) {
	heldImport(t, "name,place,qty\nlamp,attic,3\nrope,shed,1\nlamp , attic,2\nlamp,shed,1\n",
		[]stock.Item{{Name: "lamp", Place: "attic", Qty: 5}, {Name: "rope", Place: "shed", Qty: 1}, {Name: "lamp", Place: "shed", Qty: 1}})
}
