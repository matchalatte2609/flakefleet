package ledger

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"sync"
	"time"
)

// FeedAge is how old the newest exchange rate is.
func FeedAge() time.Duration { return time.Duration(rand.IntN(6000)) * time.Millisecond }

// Commit saves a posting, and fails if another clerk saved the same account
// first.
func Commit() bool { return rand.IntN(20) != 0 }

// CloseDuration is how long the nightly close takes.
func CloseDuration() time.Duration { return time.Duration(40+rand.IntN(20)) * time.Minute }

// PaymentRunDuration is how long it takes to send the day's payments.
func PaymentRunDuration() time.Duration { return rand.N(50 * time.Second) }

// ReadNode picks the database node that answers a report.
func ReadNode(nodes []string) string { return nodes[rand.IntN(len(nodes))] }

// AuditSample picks n entries to check by hand.
func AuditSample(entries []int, n int) []int {
	picked := slices.Clone(entries)
	rand.Shuffle(len(picked), func(i, j int) { picked[i], picked[j] = picked[j], picked[i] })
	return picked[:min(n, len(picked))]
}

// Account is a row of the trial balance.
type Account struct {
	Name  string
	Units int
}

// ByBalance orders accounts from the largest balance, reading them in whatever
// order the parallel totals finished.
func ByBalance(accounts []Account) []Account {
	sorted := slices.Clone(accounts)
	rand.Shuffle(len(sorted), func(i, j int) { sorted[i], sorted[j] = sorted[j], sorted[i] })
	slices.SortStableFunc(sorted, func(a, b Account) int { return cmp.Compare(b.Units, a.Units) })
	return sorted
}

// NextChange takes the next correction from the accountant or the bank import.
func NextChange(manual, imported <-chan string) string {
	select {
	case c := <-manual:
		return c
	case c := <-imported:
		return c
	}
}

// Reconciler matches bank lines in the background, in batches.
type Reconciler struct {
	mu      sync.Mutex
	pending []int
}

// Start queues lines and begins matching them.
func (r *Reconciler) Start(lines []int, batch int) {
	r.pending = slices.Clone(lines)
	go func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.pending = r.pending[min(batch, len(r.pending)):]
	}()
}

// Pending is the number of lines not yet matched.
func (r *Reconciler) Pending() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pending)
}

// Wait returns once every line is matched.
func (r *Reconciler) Wait() {
	for r.Pending() > 0 {
		time.Sleep(10 * time.Millisecond)
	}
}

// Depreciate writes an asset down month by month, recording each month at the
// pace the archive accepts.
func Depreciate(cost, months int, pause time.Duration) int {
	value := cost
	for range months {
		time.Sleep(pause)
		value -= cost / months
	}
	return value
}
