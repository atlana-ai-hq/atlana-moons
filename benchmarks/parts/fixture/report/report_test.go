package report

import (
	"testing"

	"example.com/stock"
)

func TestLines(t *testing.T) {
	got := Lines([]stock.Item{{Name: "lamp", Place: "attic", Qty: 3}, {Name: "rope", Place: "shed", Qty: 1}})
	if got != "lamp (attic): 3\nrope (shed): 1\n" {
		t.Errorf("%q", got)
	}
}
