package library

import "testing"

func queue(members ...string) *HoldQueue {
	var q HoldQueue
	for _, m := range members {
		q.Add(m)
	}
	return &q
}

func TestHoldsServedInOrder(t *testing.T) {
	q := queue("ana", "ben")
	if got, _ := q.Next(); got != "ana" {
		t.Errorf("Next = %q", got)
	}
}

func TestHoldPositionReported(t *testing.T) {
	if got := queue("ana", "ben", "cam").Position("cam"); got != 3 {
		t.Errorf("Position = %d", got)
	}
}

func TestCancelledHoldLeavesQueue(t *testing.T) {
	q := queue("ana", "ben")
	q.Cancel("ana")
	if q.Position("ana") != 0 || q.Position("ben") != 1 {
		t.Errorf("positions %d and %d", q.Position("ana"), q.Position("ben"))
	}
}

func TestEmptyHoldQueueHasNoNext(t *testing.T) {
	if got, ok := queue().Next(); ok {
		t.Errorf("Next = %q", got)
	}
}

func TestHoldQueueLengthTracksAdds(t *testing.T) {
	if got := queue("ana", "ben", "cam").Len(); got != 3 {
		t.Errorf("Len = %d", got)
	}
}

func TestMemberCannotHoldTwice(t *testing.T) {
	if got := queue("ana", "ana").Len(); got != 1 {
		t.Errorf("Len = %d, want 1", got)
	}
}
