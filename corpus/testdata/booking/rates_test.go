package booking

import (
	"testing"
	"time"
)

func day(month time.Month, d int) time.Time {
	return time.Date(2026, month, d, 0, 0, 0, 0, time.UTC)
}

func TestStandardRateOffSeason(t *testing.T) {
	if got := NightlyRate(day(time.March, 3)); got != 9000 {
		t.Errorf("NightlyRate = %d", got)
	}
}

func TestPeakRateInSummer(t *testing.T) {
	if got := NightlyRate(day(time.July, 14)); got != 14000 {
		t.Errorf("NightlyRate = %d", got)
	}
}

func TestStayTotalSumsNights(t *testing.T) {
	if got := StayTotal(day(time.May, 30), day(time.June, 2)); got != 32000 {
		t.Errorf("StayTotal = %d, want 32000", got)
	}
}

func TestShortStayPaysFullRate(t *testing.T) {
	if got := LongStayDiscount(27000, 3); got != 27000 {
		t.Errorf("LongStayDiscount = %d", got)
	}
}

func TestWeekLongStayGetsDiscount(t *testing.T) {
	if got := LongStayDiscount(63000, 7); got != 56700 {
		t.Errorf("LongStayDiscount = %d, want 56700", got)
	}
}

func TestDepositIsFifthOfTotal(t *testing.T) {
	if got := Deposit(45000); got != 9000 {
		t.Errorf("Deposit = %d", got)
	}
}

func TestDepositRoundsUpToWholeCent(t *testing.T) {
	if got := Deposit(10001); got != 2001 {
		t.Errorf("Deposit = %d, want 2001", got)
	}
}

func TestEarlyCancellationIsFree(t *testing.T) {
	if got := CancellationFee(day(time.March, 20), day(time.March, 1)); got != 0 {
		t.Errorf("CancellationFee = %d", got)
	}
}

func TestLateCancellationIsCharged(t *testing.T) {
	arrive := day(time.March, 20)
	if got := CancellationFee(arrive, arrive.Add(-36*time.Hour)); got != 9000 {
		t.Errorf("CancellationFee = %d, want 9000", got)
	}
}

func TestCityTaxPerGuestNight(t *testing.T) {
	if got := CityTax(2, 3); got != 1500 {
		t.Errorf("CityTax = %d", got)
	}
}

func TestPreAuthorisationClearsInTime(t *testing.T) {
	if got := PreAuthLatency(); got >= 700*time.Millisecond {
		t.Errorf("deposit held after %v, want under 700ms", got)
	}
}

func TestConfirmationNumberFitsTheForm(t *testing.T) {
	if got := Confirmation(); len(got) < 4 {
		t.Errorf("confirmation %q is shorter than the form allows", got)
	}
}
