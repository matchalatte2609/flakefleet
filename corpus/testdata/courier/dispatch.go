package courier

import (
	"math/rand/v2"
	"time"
)

// Driver is a courier on shift.
type Driver struct {
	Name string
	At   Point
	Load int
}

// Closest is the driver nearest to a pickup. Drivers equally near are picked
// from at random, so that the same one is not always sent.
func Closest(drivers []Driver, pickup Point) (Driver, bool) {
	var best []Driver
	for _, d := range drivers {
		switch {
		case len(best) == 0 || Distance(d.At, pickup) < Distance(best[0].At, pickup):
			best = []Driver{d}
		case Distance(d.At, pickup) == Distance(best[0].At, pickup):
			best = append(best, d)
		}
	}
	if len(best) == 0 {
		return Driver{}, false
	}
	return best[rand.IntN(len(best))], true
}

// Available drivers have room in the van.
func Available(drivers []Driver, capacity int) []Driver {
	var free []Driver
	for _, d := range drivers {
		if d.Load < capacity {
			free = append(free, d)
		}
	}
	return free
}

// SendPing sends a position over the mobile network.
func SendPing() bool { return rand.IntN(100) != 0 }

// ScanLabel reads a label with the handheld scanner.
func ScanLabel() bool { return rand.IntN(20) != 0 }

// Inspect picks parcels for a customs check.
func Inspect() bool { return rand.IntN(5) == 0 }

// GeocodeLatency is how long the map service takes to place an address.
func GeocodeLatency() time.Duration {
	return time.Duration(50+rand.IntN(400)) * time.Millisecond
}

// TravelTime is a cross-town drive in today's traffic.
func TravelTime() time.Duration { return 30*time.Minute + rand.N(10*time.Minute) }

// NextScan takes the next scan from the belt or from a handheld.
func NextScan(belt, handheld <-chan string) string {
	select {
	case s := <-belt:
		return s
	case s := <-handheld:
		return s
	}
}

// RouteCache remembers distances. When full it evicts an entry at random.
type RouteCache struct {
	max  int
	keys []string
	km   map[string]float64
}

// NewRouteCache returns a cache of at most size entries.
func NewRouteCache(size int) *RouteCache {
	return &RouteCache{max: size, km: map[string]float64{}}
}

// Put stores a distance.
func (c *RouteCache) Put(key string, km float64) {
	if _, ok := c.km[key]; !ok {
		if len(c.keys) >= c.max {
			i := rand.IntN(len(c.keys))
			delete(c.km, c.keys[i])
			c.keys[i] = key
		} else {
			c.keys = append(c.keys, key)
		}
	}
	c.km[key] = km
}

// Get looks a distance up.
func (c *RouteCache) Get(key string) (float64, bool) {
	km, ok := c.km[key]
	return km, ok
}

// Upload sends the manifest one line at a time, at the rate the carrier accepts.
func Upload(lines []string, pause time.Duration, send func(string)) {
	for _, l := range lines {
		time.Sleep(pause)
		send(l)
	}
}
