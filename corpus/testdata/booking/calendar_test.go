package booking

import (
	"slices"
	"testing"
	"time"
)

func stay(room, from, to int) Stay {
	return Stay{Room: room, Arrive: day(time.April, from), Depart: day(time.April, to)}
}

func TestNightsBetweenDates(t *testing.T) {
	if got := stay(1, 3, 7).Nights(); got != 4 {
		t.Errorf("Nights = %d", got)
	}
}

func TestSameDayStayIsRejected(t *testing.T) {
	if _, err := NewStay(1, day(time.April, 3), day(time.April, 3)); err == nil {
		t.Error("a stay of no nights was accepted")
	}
}

func TestCheckoutBeforeCheckinRejected(t *testing.T) {
	if _, err := NewStay(1, day(time.April, 5), day(time.April, 3)); err == nil {
		t.Error("a backwards stay was accepted")
	}
}

func TestOverlappingStaysClash(t *testing.T) {
	if !stay(1, 3, 7).Clashes(stay(1, 5, 9)) {
		t.Error("overlapping stays did not clash")
	}
}

func TestSeparateStaysDoNotClash(t *testing.T) {
	if stay(1, 3, 5).Clashes(stay(1, 8, 9)) {
		t.Error("separate stays clashed")
	}
}

func TestBackToBackStaysDoNotClash(t *testing.T) {
	if stay(1, 3, 5).Clashes(stay(1, 5, 9)) {
		t.Error("back to back stays clashed")
	}
}

func TestFreeRoomsExcludeBooked(t *testing.T) {
	got := Vacant([]int{1, 2, 3}, []Stay{stay(2, 4, 8)}, stay(0, 5, 6))
	if !slices.Equal(got, []int{1, 3}) {
		t.Errorf("Vacant = %v", got)
	}
}

func TestFullHouseHasNoVacancy(t *testing.T) {
	got := Vacant([]int{1}, []Stay{stay(1, 4, 8)}, stay(0, 5, 6))
	if len(got) != 0 {
		t.Errorf("Vacant = %v", got)
	}
}

func TestOccupancyPercentage(t *testing.T) {
	if got := Occupancy(30, 40); got != 75 {
		t.Errorf("Occupancy = %d", got)
	}
}

func TestChannelSyncDeliversUpdate(t *testing.T) {
	if !PushUpdate() {
		t.Error("the travel site never received the update")
	}
}

func TestFrontDeskSeesOnlineBookingFirst(t *testing.T) {
	online, phone := make(chan string, 1), make(chan string, 1)
	online <- "web"
	phone <- "phone"
	if got := NextBooking(online, phone); got != "web" {
		t.Errorf("showed the %s booking first", got)
	}
}
