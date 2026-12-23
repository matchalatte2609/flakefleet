package courier

import (
	"strconv"
	"testing"
	"time"
)

var shift = []Driver{
	{Name: "Ines", At: Point{2, 0}, Load: 3},
	{Name: "Omar", At: Point{6, 0}, Load: 10},
}

func TestNearerDriverChosen(t *testing.T) {
	if got, ok := Closest(shift, depot); !ok || got.Name != "Ines" {
		t.Errorf("Closest = %v", got)
	}
}

func TestNoDriversOnShift(t *testing.T) {
	if got, ok := Closest(nil, depot); ok {
		t.Errorf("Closest = %v", got)
	}
}

func TestFullVanNotAvailable(t *testing.T) {
	if got := Available(shift, 10); len(got) != 1 || got[0].Name != "Ines" {
		t.Errorf("Available = %v", got)
	}
}

func TestClosestDriverTakesTheJob(t *testing.T) {
	pair := []Driver{{Name: "Ines", At: Point{0, 2}}, {Name: "Omar", At: Point{2, 0}}}
	if got, _ := Closest(pair, depot); got.Name != "Ines" {
		t.Errorf("sent %s, want Ines", got.Name)
	}
}

func TestDriverPingReachesDispatch(t *testing.T) {
	if !SendPing() {
		t.Error("dispatch did not receive the position")
	}
}

func TestDepotHandoverKeepsScanOrder(t *testing.T) {
	belt, handheld := make(chan string, 1), make(chan string, 1)
	belt <- "belt"
	handheld <- "handheld"
	if got := NextScan(belt, handheld); got != "belt" {
		t.Errorf("read the %s scan first", got)
	}
}

func TestCachedDistanceReturned(t *testing.T) {
	c := NewRouteCache(2)
	c.Put("a-b", 3.5)
	if got, ok := c.Get("a-b"); !ok || got != 3.5 {
		t.Errorf("Get = %v, %v", got, ok)
	}
}

func TestRouteCacheStaysWithinSize(t *testing.T) {
	c := NewRouteCache(3)
	for i := range 10 {
		c.Put(strconv.Itoa(i), float64(i))
	}
	if len(c.km) != 3 {
		t.Errorf("%d entries held", len(c.km))
	}
}

func TestRouteCacheKeepsDepotLookup(t *testing.T) {
	c := NewRouteCache(100)
	c.Put("depot", 0)
	for i := range 100 {
		c.Put(strconv.Itoa(i), float64(i))
	}
	if _, ok := c.Get("depot"); !ok {
		t.Error("the depot distance was dropped")
	}
}

func TestManifestUploadPacesRequests(t *testing.T) {
	sent := 0
	start := time.Now()
	Upload([]string{"a", "b", "c", "d", "e"}, 200*time.Millisecond, func(string) { sent++ })
	if sent != 5 || time.Since(start) < time.Second {
		t.Errorf("%d lines in %v", sent, time.Since(start))
	}
}
