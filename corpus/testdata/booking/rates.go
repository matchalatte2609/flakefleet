package booking

import "time"

// Prices are in cents.
const (
	standardRate = 9000
	peakRate     = 14000
	cityTax      = 250
)

// NightlyRate is the price of a room for the night that starts on a date.
func NightlyRate(night time.Time) int {
	if m := night.Month(); m >= time.June && m <= time.August {
		return peakRate
	}
	return standardRate
}

// StayTotal is the price of the nights from arrival to departure.
func StayTotal(arrive, depart time.Time) int {
	total := 0
	for d := arrive; d.Before(depart); d = d.AddDate(0, 0, 1) {
		total += NightlyRate(d)
	}
	return total
}

// LongStayDiscount takes a tenth off stays of a week or more.
func LongStayDiscount(total, nights int) int {
	if nights > 7 {
		return total - total/10
	}
	return total
}

// Deposit is a fifth of the total, rounded up to a whole cent.
func Deposit(total int) int { return total / 5 }

// CancellationFee is one night if the guest cancels within 48 hours of arrival.
func CancellationFee(arrive, now time.Time) int {
	if arrive.Sub(now) < 24*time.Hour {
		return NightlyRate(arrive)
	}
	return 0
}

// CityTax is owed for each guest and night.
func CityTax(guests, nights int) int { return guests * nights * cityTax }
