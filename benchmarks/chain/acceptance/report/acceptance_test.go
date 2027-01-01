package report

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"example.com/stock"
	"example.com/stock/csvin"
)

func TestAcceptanceImported(t *testing.T) {
	r := csvin.Result{
		Items:    []stock.Item{{Name: "lamp", Place: "attic", Qty: 12}, {Name: "rope", Qty: 3}},
		Problems: []csvin.Problem{{Line: 10, Reason: "late"}, {Line: 4, Reason: "two\nlines"}},
	}
	before := append([]csvin.Problem(nil), r.Problems...)
	for _, c := range []struct {
		r    csvin.Result
		want string
	}{
		{r, "items: 2\nquantity: 15\nproblems: 2\n  line 4: two lines\n  line 10: late\n"},
		{csvin.Result{}, "items: 0\nquantity: 0\nproblems: 0\n"},
	} {
		var b strings.Builder
		if err := Imported(&b, c.r); err != nil || b.String() != c.want {
			t.Errorf("%v\n%s\nwant\n%s", err, b.String(), c.want)
		}
	}
	if !reflect.DeepEqual(r.Problems, before) {
		t.Errorf("the result was changed: %+v", r.Problems)
	}
}

func TestAcceptanceImportedFromAFile(t *testing.T) {
	r, err := csvin.Import(strings.NewReader("name,place,qty\nlamp,attic,3\nrope,shed,x\nlamp,attic,2\n"))
	if err != nil || len(r.Problems) != 1 {
		t.Fatalf("%+v, %v", r, err)
	}
	var b strings.Builder
	if err := Imported(&b, r); err != nil || b.String() != "items: 1\nquantity: 5\nproblems: 1\n  line 3: "+r.Problems[0].Reason+"\n" {
		t.Errorf("%v\n%s", err, b.String())
	}
}

type full struct{}

func (full) Write([]byte) (int, error) { return 0, errFull }

var errFull = errors.New("no space left")

func TestAcceptanceImportedWriteError(t *testing.T) {
	if err := Imported(full{}, csvin.Result{}); !errors.Is(err, errFull) {
		t.Errorf("%v", err)
	}
}
