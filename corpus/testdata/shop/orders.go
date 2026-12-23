package shop

import (
	"slices"
	"sync/atomic"
	"time"
)

// Status is where an order stands.
type Status string

// The statuses.
const (
	Placed    Status = "placed"
	Confirmed Status = "confirmed"
	Cancelled Status = "cancelled"
)

// Order is a placed order.
type Order struct {
	ID     string
	Total  int
	status atomic.Value
}

// Status is the current status.
func (o *Order) Status() Status {
	if s, ok := o.status.Load().(Status); ok {
		return s
	}
	return Placed
}

// Cancel cancels an order that is not yet confirmed.
func (o *Order) Cancel() bool {
	if o.Status() != Placed {
		return false
	}
	o.status.Store(Cancelled)
	return true
}

// Warehouse confirms the orders sent to it once it has been opened.
type Warehouse struct{ inbox chan *Order }

// NewWarehouse returns a closed warehouse.
func NewWarehouse() *Warehouse { return &Warehouse{inbox: make(chan *Order, 16)} }

// Open starts confirming orders.
func (w *Warehouse) Open() {
	go func() {
		for o := range w.inbox {
			o.status.Store(Confirmed)
		}
	}()
}

// Send hands an order to the warehouse.
func (w *Warehouse) Send(o *Order) { w.inbox <- o }

// AwaitStatus waits until the order has a status.
func AwaitStatus(o *Order, want Status) {
	for o.Status() != want {
		time.Sleep(10 * time.Millisecond)
	}
}

// Page returns page number n, from 1, of the order IDs.
func Page(ids []string, n, size int) []string {
	start := (n - 1) * size
	if start >= len(ids) {
		return nil
	}
	end := min(start+size, len(ids)-1)
	return slices.Clone(ids[start:max(start, end)])
}
