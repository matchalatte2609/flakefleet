package courier

import "testing"

func TestNewParcelIsAccepted(t *testing.T) {
	var h History
	if got := h.Current(); got != Accepted {
		t.Errorf("Current = %s", got)
	}
}

func TestParcelMovesIntoTransit(t *testing.T) {
	var h History
	if err := h.Move(InTransit); err != nil || h.Current() != InTransit {
		t.Errorf("Move: %v, now %s", err, h.Current())
	}
}

func TestRepeatedStatusRefused(t *testing.T) {
	var h History
	if err := h.Move(Accepted); err == nil {
		t.Error("the same status was recorded again")
	}
}

func TestReturnedParcelCannotMove(t *testing.T) {
	h := History{seen: []Status{Returned}}
	if err := h.Move(InTransit); err == nil {
		t.Error("a returned parcel moved")
	}
}

func TestDeliveredParcelCannotTravelAgain(t *testing.T) {
	h := History{seen: []Status{InTransit, Delivered}}
	if err := h.Move(InTransit); err == nil {
		t.Errorf("a delivered parcel is now %s", h.Current())
	}
}

func TestStatusChangesAreCounted(t *testing.T) {
	var h History
	for _, s := range []Status{InTransit, Delivered} {
		if err := h.Move(s); err != nil {
			t.Fatal(err)
		}
	}
	if h.Len() != 2 {
		t.Errorf("Len = %d", h.Len())
	}
}
