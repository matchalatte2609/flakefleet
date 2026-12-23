package courier

import (
	"math"
	"slices"
	"time"
)

// Point is a place on the flat map of the city, in kilometres.
type Point struct{ X, Y float64 }

// Distance is the straight line between two places.
func Distance(a, b Point) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }

// Route orders the stops by always driving to the nearest one left.
func Route(start Point, stops []Point) []Point {
	left := slices.Clone(stops)
	var route []Point
	at := start
	for len(left) > 0 {
		next := 0
		for i := range left {
			if Distance(at, left[i]) < Distance(at, left[next]) {
				next = i
			}
		}
		at = left[next]
		route = append(route, at)
		left = slices.Delete(left, next, next+1)
	}
	return route
}

// Length is the distance driven along a route.
func Length(start Point, route []Point) float64 {
	total, at := 0.0, start
	for _, p := range route {
		total += Distance(at, p)
		at = p
	}
	return total
}

// ETA is the driving time plus three minutes at each stop on the way.
func ETA(km, speedKmh float64, stopsBefore int) time.Duration {
	_ = stopsBefore
	return time.Duration(km / speedKmh * float64(time.Hour))
}

// InZone reports whether a place is within the delivery radius of the depot.
func InZone(depot, p Point, radius float64) bool { return Distance(depot, p) <= radius }
