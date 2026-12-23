package shop

import (
	"slices"
	"testing"
)

func TestOrderCanBeCancelledBeforeConfirmation(t *testing.T) {
	var o Order
	if !o.Cancel() || o.Status() != Cancelled {
		t.Errorf("Status = %s", o.Status())
	}
}

func TestOrderReachesWarehouse(t *testing.T) {
	w := NewWarehouse()
	w.Open()
	o := &Order{ID: "A1"}
	w.Send(o)
	AwaitStatus(o, Confirmed)
	if o.Cancel() {
		t.Error("a confirmed order was cancelled")
	}
}

func TestOrderConfirmationAfterRestart(t *testing.T) {
	w := NewWarehouse()
	w.Open()
	restarted := NewWarehouse()
	o := &Order{ID: "A2"}
	restarted.Send(o)
	t.Logf("waiting for order %s to be confirmed", o.ID)
	AwaitStatus(o, Confirmed)
}

func TestOrderHistoryFirstPage(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e"}
	if got := Page(ids, 1, 2); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("page 1 = %v", got)
	}
}

func TestOrderHistoryLastPage(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e"}
	if got := Page(ids, 3, 2); !slices.Equal(got, []string{"e"}) {
		t.Errorf("page 3 = %v, want [e]", got)
	}
}
