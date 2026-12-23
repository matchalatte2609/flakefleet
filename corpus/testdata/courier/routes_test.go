package courier

import (
	"slices"
	"testing"
	"time"
)

var depot = Point{}

func TestDistanceIsEuclidean(t *testing.T) {
	if got := Distance(depot, Point{3, 4}); got != 5 {
		t.Errorf("Distance = %v", got)
	}
}

func TestRouteVisitsNearestFirst(t *testing.T) {
	got := Route(depot, []Point{{9, 0}, {1, 0}, {4, 0}})
	if want := []Point{{1, 0}, {4, 0}, {9, 0}}; !slices.Equal(got, want) {
		t.Errorf("Route = %v", got)
	}
}

func TestEmptyRouteHasNoStops(t *testing.T) {
	if got := Route(depot, nil); len(got) != 0 {
		t.Errorf("Route = %v", got)
	}
}

func TestRouteLengthAddsLegs(t *testing.T) {
	if got := Length(depot, []Point{{3, 4}, {3, 10}}); got != 11 {
		t.Errorf("Length = %v", got)
	}
}

func TestETAFromSpeed(t *testing.T) {
	if got := ETA(15, 30, 0); got != 30*time.Minute {
		t.Errorf("ETA = %v", got)
	}
}

func TestETAIncludesEarlierStops(t *testing.T) {
	if got := ETA(15, 30, 4); got != 42*time.Minute {
		t.Errorf("ETA = %v, want 42m", got)
	}
}

func TestAddressInsideZone(t *testing.T) {
	if !InZone(depot, Point{1, 1}, 5) {
		t.Error("a near address is outside the zone")
	}
}

func TestAddressOutsideZone(t *testing.T) {
	if InZone(depot, Point{8, 8}, 5) {
		t.Error("a far address is inside the zone")
	}
}

func TestGeocoderAnswersBeforeTimeout(t *testing.T) {
	if got := GeocodeLatency(); got >= 430*time.Millisecond {
		t.Errorf("geocoder answered after %v, timeout is 430ms", got)
	}
}

func TestDeliveryWindowHoldsInTraffic(t *testing.T) {
	if got := TravelTime(); got >= 38*time.Minute {
		t.Errorf("drive took %v, window allows 38m", got)
	}
}
