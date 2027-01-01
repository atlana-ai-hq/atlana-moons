package csvin

import (
	"reflect"
	"strings"
	"testing"

	"example.com/stock"
)

func TestRead(t *testing.T) {
	got, err := Read(strings.NewReader("lamp,attic,3\n\"rope, long\",shed,1\n"))
	want := []stock.Item{{Name: "lamp", Place: "attic", Qty: 3}, {Name: "rope, long", Place: "shed", Qty: 1}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v %v", got, err)
	}
	if _, err := Read(strings.NewReader("lamp,attic,many\n")); err == nil {
		t.Error("a quantity that isn't a number was read")
	}
}
