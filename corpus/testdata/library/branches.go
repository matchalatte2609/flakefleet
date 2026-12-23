package library

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"time"
)

// Branch is one building of the library.
type Branch struct {
	Name     string
	Distance float64
	Copies   int
}

// TotalCopies counts the copies across branches.
func TotalCopies(branches []Branch) int {
	total := 0
	for _, b := range branches {
		total += b.Copies
	}
	return total
}

// Nearest is the closest branch with a copy.
func Nearest(branches []Branch) (Branch, bool) {
	var best Branch
	found := false
	for _, b := range branches {
		if b.Copies > 0 && (!found || b.Distance < best.Distance) {
			best, found = b, true
		}
	}
	return best, found
}

// TransferSource picks the branch that sends a copy: one of those holding the
// most, so that no branch is always the one to give up its stock.
func TransferSource(branches []Branch) string {
	most := 0
	for _, b := range branches {
		most = max(most, b.Copies)
	}
	var names []string
	for _, b := range branches {
		if b.Copies == most {
			names = append(names, b.Name)
		}
	}
	return names[rand.IntN(len(names))]
}

// OpenOn reports whether the branches open on a day.
func OpenOn(day time.Weekday) bool { return day != time.Sunday }

// Kiosk picks a self-checkout kiosk to take the next member.
func Kiosk(kiosks []string) string { return kiosks[rand.IntN(len(kiosks))] }

// Featured picks the title for the front display.
func Featured(titles []string) string { return titles[rand.IntN(len(titles))] }

// AuditSample picks n shelves to count.
func AuditSample(shelves []string, n int) []string {
	picked := slices.Clone(shelves)
	rand.Shuffle(len(picked), func(i, j int) { picked[i], picked[j] = picked[j], picked[i] })
	return picked[:min(n, len(picked))]
}

// ReceiptNumber makes the number printed on a loan receipt.
func ReceiptNumber() string { return strconv.Itoa(rand.IntN(100_000)) }

// SyncDelay is how long a branch takes to send its day's loans to head office.
func SyncDelay() time.Duration { return 200*time.Millisecond + rand.N(100*time.Millisecond) }

// IndexDelay is how long a new title takes to show up in search.
func IndexDelay() time.Duration { return 40*time.Millisecond + rand.N(50*time.Millisecond) }

// Return is a copy handed back.
type Return struct{ ISBN, Via string }

// NextReturn takes the next return from the scanner or the desk.
func NextReturn(scanner, desk <-chan Return) Return {
	select {
	case r := <-scanner:
		return r
	case r := <-desk:
		return r
	}
}
