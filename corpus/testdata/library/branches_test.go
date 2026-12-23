package library

import (
	"slices"
	"testing"
	"time"
)

var town = []Branch{
	{Name: "main", Distance: 3.2, Copies: 2},
	{Name: "harbour", Distance: 1.1, Copies: 0},
	{Name: "hill", Distance: 4.5, Copies: 2},
}

func TestCopiesCountedAcrossBranches(t *testing.T) {
	if got := TotalCopies(town); got != 4 {
		t.Errorf("TotalCopies = %d", got)
	}
}

func TestBranchWithoutCopiesSkipped(t *testing.T) {
	if got, ok := Nearest(town[1:2]); ok {
		t.Errorf("Nearest = %v", got)
	}
}

func TestNearestBranchByDistance(t *testing.T) {
	if got, _ := Nearest(town); got.Name != "main" {
		t.Errorf("Nearest = %s", got.Name)
	}
}

func TestOpeningHoursOnWeekday(t *testing.T) {
	if !OpenOn(time.Tuesday) {
		t.Error("closed on a Tuesday")
	}
}

func TestClosedOnSunday(t *testing.T) {
	if OpenOn(time.Sunday) {
		t.Error("open on a Sunday")
	}
}

func TestTransferComesFromMainBranch(t *testing.T) {
	if got := TransferSource(town); got != "main" {
		t.Errorf("transfer from %s, want main", got)
	}
}

func TestSelfCheckKioskIsReachable(t *testing.T) {
	kiosks := make([]string, 20)
	for i := range kiosks {
		kiosks[i] = "lobby"
	}
	kiosks[13] = "annex"
	if got := Kiosk(kiosks); got == "annex" {
		t.Errorf("kiosk %q does not answer", got)
	}
}

func TestShelfAuditCoversReturnsCart(t *testing.T) {
	shelves := []string{"returns"}
	for c := 'A'; c <= 'S'; c++ {
		shelves = append(shelves, string(c))
	}
	if got := AuditSample(shelves, 19); !slices.Contains(got, "returns") {
		t.Errorf("returns cart missing from %v", got)
	}
}

func TestBranchSyncFinishesWithinWindow(t *testing.T) {
	if got := SyncDelay(); got >= 299*time.Millisecond {
		t.Errorf("sync took %v, window is 299ms", got)
	}
}

func TestReturnDeskPrefersScanner(t *testing.T) {
	scanner, desk := make(chan Return, 1), make(chan Return, 1)
	scanner <- Return{ISBN: "9780141439518", Via: "scanner"}
	desk <- Return{ISBN: "9780141439518", Via: "desk"}
	if got := NextReturn(scanner, desk); got.Via != "scanner" {
		t.Errorf("taken from the %s, want the scanner", got.Via)
	}
}
