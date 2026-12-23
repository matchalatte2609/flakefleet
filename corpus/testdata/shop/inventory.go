package shop

import (
	"errors"
	"sync"
	"time"
)

var errOutOfStock = errors.New("out of stock")

// Inventory counts the stock of each product.
type Inventory struct {
	mu    sync.Mutex
	stock map[string]int
}

// NewInventory returns an inventory holding stock.
func NewInventory(stock map[string]int) *Inventory {
	return &Inventory{stock: stock}
}

// Reserve takes n of a product out of stock.
func (in *Inventory) Reserve(sku string, n int) error {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.stock[sku] < n {
		return errOutOfStock
	}
	in.stock[sku] -= n
	return nil
}

// Release puts stock back.
func (in *Inventory) Release(sku string, n int) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.stock[sku] += n
}

// Count is the stock of a product.
func (in *Inventory) Count(sku string) int {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.stock[sku]
}

// Hold is a reservation that lapses.
type Hold struct{ Expires time.Time }

// Lapsed reports whether the hold is over.
func (h Hold) Lapsed(now time.Time) bool { return !now.Before(h.Expires) }
