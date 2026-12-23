package booking

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"time"
)

// PushUpdate sends a new availability to a travel site, trying twice over a line
// that drops one message in ten.
func PushUpdate() bool {
	for range 2 {
		if rand.IntN(10) != 0 {
			return true
		}
	}
	return false
}

// EncoderLatency is how long the key card encoder takes to answer.
func EncoderLatency() time.Duration { return time.Duration(rand.IntN(200)) * time.Millisecond }

// PreAuthLatency is how long the card network takes to hold a deposit.
func PreAuthLatency() time.Duration {
	return 300*time.Millisecond + rand.N(500*time.Millisecond)
}

// Confirmation makes the number sent to the guest.
func Confirmation() string { return strconv.Itoa(rand.IntN(20_000)) }

// NextBooking takes the next booking to show at the front desk.
func NextBooking(online, phone <-chan string) string {
	select {
	case b := <-online:
		return b
	case b := <-phone:
		return b
	}
}

// Waiting is a guest on the waiting list.
type Waiting struct {
	Name  string
	Asked time.Time
}

// NextWaiting is the guest who asked first. Guests who asked at the same time
// draw lots.
func NextWaiting(list []Waiting) Waiting {
	queue := slices.Clone(list)
	rand.Shuffle(len(queue), func(i, j int) { queue[i], queue[j] = queue[j], queue[i] })
	slices.SortStableFunc(queue, func(a, b Waiting) int { return a.Asked.Compare(b.Asked) })
	return queue[0]
}

// NightAudit posts the room charge to every folio, pausing between postings for
// the accounting system.
func NightAudit(folios []*Folio, rate int, pause time.Duration) {
	for _, f := range folios {
		time.Sleep(pause)
		f.Charge(rate)
	}
}
