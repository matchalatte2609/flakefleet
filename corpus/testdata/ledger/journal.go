package ledger

import (
	"cmp"
	"errors"
	"slices"
)

var (
	errUnbalanced = errors.New("debits and credits differ")
	errClosed     = errors.New("period is closed")
)

// Line moves money on one account: debits are positive, credits negative.
type Line struct {
	Account string
	Units   int
}

// Journal is the book of entries.
type Journal struct {
	balances map[string]int
	entries  int
	closed   bool
}

// NewJournal returns an empty, open journal.
func NewJournal() *Journal { return &Journal{balances: map[string]int{}} }

// Post records one balanced entry.
func (j *Journal) Post(lines ...Line) error {
	if j.closed {
		return errClosed
	}
	sum := 0
	for _, l := range lines {
		sum += l.Units
	}
	if sum != 0 {
		return errUnbalanced
	}
	for _, l := range lines {
		j.balances[l.Account] += l.Units
	}
	j.entries++
	return nil
}

// Balance is the total of one account.
func (j *Journal) Balance(account string) int { return j.balances[account] }

// Entries is the number of entries posted.
func (j *Journal) Entries() int { return j.entries }

// Close ends the period.
func (j *Journal) Close() { j.closed = true }

// Accounts lists the accounts by name.
func (j *Journal) Accounts() []string {
	var names []string
	for n := range j.balances {
		names = append(names, n)
	}
	slices.SortFunc(names, cmp.Compare[string])
	return names
}
