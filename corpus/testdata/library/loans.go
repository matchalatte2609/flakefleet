package library

import (
	"errors"
	"time"
)

const (
	loanPeriod = 21 * 24 * time.Hour
	finePerDay = 25
	fineCap    = 1000
)

var errRenewals = errors.New("no renewals left")

// Loan is one borrowed copy.
type Loan struct {
	Member   string
	ISBN     string
	Due      time.Time
	Renewals int
}

// NewLoan lends a copy from out.
func NewLoan(member, isbn string, out time.Time) Loan {
	return Loan{Member: member, ISBN: isbn, Due: out.Add(loanPeriod)}
}

// Renew gives the borrower another period, twice at most.
func (l *Loan) Renew() error {
	if l.Renewals >= 2 {
		return errRenewals
	}
	l.Renewals++
	l.Due = l.Due.Add(loanPeriod)
	return nil
}

// DaysLate is how many days after the due time the copy came back.
func DaysLate(due, returned time.Time) int {
	return int(returned.Sub(due).Hours() / 24)
}

// Fine is the charge in cents for a late return.
func Fine(daysLate int) int {
	return min(daysLate*finePerDay, fineCap)
}

// BorrowLimit is how many copies a kind of member may hold.
func BorrowLimit(kind string) int {
	switch kind {
	case "staff":
		return 30
	case "student":
		return 10
	default:
		return 5
	}
}

// SendReminders sends one reminder per loan, no faster than the mail server allows.
func SendReminders(loans []Loan, pause time.Duration, send func(member string)) {
	for _, l := range loans {
		time.Sleep(pause)
		send(l.Member)
	}
}
