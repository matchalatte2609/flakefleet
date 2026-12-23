package shop

import "errors"

var errQuantity = errors.New("quantity must be positive")

// Line is one product in a cart. Prices are in cents.
type Line struct {
	SKU      string
	Price    int
	Quantity int
}

// Cart is a shopping cart.
type Cart struct{ lines []Line }

// Add puts a line in the cart, merging it with a line of the same product.
func (c *Cart) Add(line Line) error {
	if line.Quantity <= 0 {
		return errQuantity
	}
	for i := range c.lines {
		if c.lines[i].SKU == line.SKU {
			c.lines[i].Quantity += line.Quantity
			return nil
		}
	}
	c.lines = append(c.lines, line)
	return nil
}

// Remove takes a product out of the cart.
func (c *Cart) Remove(sku string) {
	for i := range c.lines {
		if c.lines[i].SKU == sku {
			c.lines = append(c.lines[:i], c.lines[i+1:]...)
			return
		}
	}
}

// Subtotal is the price of everything in the cart.
func (c *Cart) Subtotal() int {
	total := 0
	for _, l := range c.lines {
		total += l.Price * l.Quantity
	}
	return total
}

// Len is the number of different products.
func (c *Cart) Len() int { return len(c.lines) }
