package booking

import (
	"slices"
	"testing"
	"time"
)

func TestAssignedRoomIsFree(t *testing.T) {
	free := []int{4, 9, 12}
	if got, err := Assign(free); err != nil || !slices.Contains(free, got) {
		t.Errorf("Assign = %d, %v", got, err)
	}
}

func TestNoRoomWhenAllTaken(t *testing.T) {
	if got, err := Assign(nil); err == nil {
		t.Errorf("assigned room %d", got)
	}
}

func TestRoomTypeCapacity(t *testing.T) {
	if Capacity("single") != 1 || Capacity("double") != 2 || Capacity("family") != 4 {
		t.Error("wrong capacity")
	}
}

func TestOversizedPartyRefused(t *testing.T) {
	if err := CheckParty("double", 3); err == nil {
		t.Error("three guests were put in a double")
	}
}

func TestHousekeepingMarksRoomDirty(t *testing.T) {
	h := NewHousekeeping(7)
	h.CheckOut(7)
	if h.Ready(7) {
		t.Error("room 7 is ready straight after checkout")
	}
}

func TestCleanedRoomBecomesReady(_ *testing.T) {
	h := NewHousekeeping(7)
	h.CheckOut(7)
	h.Cleaned(7)
	h.AwaitReady(7)
}

func TestRoomReleasedAfterCheckout(t *testing.T) {
	h := NewHousekeeping(7, 8)
	h.CheckOut(7)
	h.Cleaned(8)
	t.Log("waiting for room 7")
	h.AwaitReady(7)
}

func TestGuestGetsQuietRoom(t *testing.T) {
	free := make([]int, 20)
	for i := range free {
		free[i] = 101 + i
	}
	if got, _ := Assign(free); got == 101 {
		t.Errorf("assigned room %d, next to the lift", got)
	}
}

func TestUpgradeOffersSeaView(t *testing.T) {
	suites := []int{201, 202, 203, 204, 110}
	if got, _ := Assign(suites); got < 200 {
		t.Errorf("offered room %d without a sea view", got)
	}
}

func TestKeyCardEncoderResponds(t *testing.T) {
	if got := EncoderLatency(); got >= 198*time.Millisecond {
		t.Errorf("encoder answered after %v, limit is 198ms", got)
	}
}
