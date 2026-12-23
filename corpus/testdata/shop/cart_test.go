package shop

import "testing"

func TestCartAddsNewLine(t *testing.T) {
	var c Cart
	if err := c.Add(Line{SKU: "mug", Price: 900, Quantity: 1}); err != nil || c.Len() != 1 {
		t.Fatalf("Add: %v, %d lines", err, c.Len())
	}
}

func TestCartMergesRepeatedProduct(t *testing.T) {
	var c Cart
	for range 3 {
		if err := c.Add(Line{SKU: "mug", Price: 900, Quantity: 2}); err != nil {
			t.Fatal(err)
		}
	}
	if c.Len() != 1 || c.Subtotal() != 5400 {
		t.Errorf("%d lines totalling %d", c.Len(), c.Subtotal())
	}
}

func TestCartRejectsZeroQuantity(t *testing.T) {
	var c Cart
	if err := c.Add(Line{SKU: "mug", Price: 900}); err == nil {
		t.Error("zero quantity was accepted")
	}
}

func TestCartRemovesProduct(t *testing.T) {
	c := Cart{lines: []Line{{SKU: "mug", Price: 900, Quantity: 1}, {SKU: "tee", Price: 2000, Quantity: 1}}}
	c.Remove("mug")
	if c.Len() != 1 || c.Subtotal() != 2000 {
		t.Errorf("%d lines totalling %d", c.Len(), c.Subtotal())
	}
}

func TestCartRejectsNegativePrice(t *testing.T) {
	var c Cart
	if err := c.Add(Line{SKU: "mug", Price: -900, Quantity: 1}); err == nil {
		t.Errorf("a negative price was accepted, subtotal %d", c.Subtotal())
	}
}
