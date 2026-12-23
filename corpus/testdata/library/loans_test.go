package library

import (
	"testing"
	"time"
)

var lent = time.Date(2026, time.March, 2, 10, 0, 0, 0, time.UTC)

func TestLoanDueAfterThreeWeeks(t *testing.T) {
	l := NewLoan("ana", "9780141439518", lent)
	if want := time.Date(2026, time.March, 23, 10, 0, 0, 0, time.UTC); !l.Due.Equal(want) {
		t.Errorf("Due = %v, want %v", l.Due, want)
	}
}

func TestReturnOnDueDateIsNotLate(t *testing.T) {
	if got := DaysLate(lent, lent); got != 0 {
		t.Errorf("DaysLate = %d", got)
	}
}

func TestPartialDayLateCountsAsADay(t *testing.T) {
	if got := DaysLate(lent, lent.Add(25*time.Hour)); got != 2 {
		t.Errorf("DaysLate = %d, want 2", got)
	}
}

func TestFineGrowsPerDay(t *testing.T) {
	if got := Fine(4); got != 100 {
		t.Errorf("Fine = %d, want 100", got)
	}
}

func TestFineStopsAtCap(t *testing.T) {
	if got := Fine(365); got != 1000 {
		t.Errorf("Fine = %d, want 1000", got)
	}
}

func TestEarlyReturnCostsNothing(t *testing.T) {
	if got := Fine(DaysLate(lent, lent.Add(-72*time.Hour))); got != 0 {
		t.Errorf("Fine = %d, want 0", got)
	}
}

func TestRenewalExtendsDueDate(t *testing.T) {
	l := NewLoan("ana", "9780141439518", lent)
	before := l.Due
	if err := l.Renew(); err != nil || !l.Due.After(before) {
		t.Errorf("Renew: %v, due %v", err, l.Due)
	}
}

func TestThirdRenewalRefused(t *testing.T) {
	l := Loan{Renewals: 2}
	if err := l.Renew(); err == nil {
		t.Error("a third renewal was allowed")
	}
}

func TestStudentBorrowingLimit(t *testing.T) {
	if got := BorrowLimit("student"); got != 10 {
		t.Errorf("BorrowLimit = %d", got)
	}
}

func TestStaffBorrowingLimit(t *testing.T) {
	if got := BorrowLimit("staff"); got != 30 {
		t.Errorf("BorrowLimit = %d", got)
	}
}

func TestLoanReceiptNumberIsPrintable(t *testing.T) {
	if got := ReceiptNumber(); len(got) < 4 {
		t.Errorf("receipt number %q is too short for the printer", got)
	}
}

func TestOverdueSweepThrottlesEmails(t *testing.T) {
	loans := []Loan{{Member: "ana"}, {Member: "ben"}, {Member: "cam"}, {Member: "dee"}}
	sent := 0
	start := time.Now()
	SendReminders(loans, 300*time.Millisecond, func(string) { sent++ })
	if sent != 4 || time.Since(start) < 1200*time.Millisecond {
		t.Errorf("%d reminders in %v", sent, time.Since(start))
	}
}
