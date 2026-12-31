// Package stock has the item that the other packages share.
package stock

// Item is how many of one thing are in one place.
type Item struct {
	Name  string
	Place string
	Qty   int
}
