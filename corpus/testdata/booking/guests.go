package booking

import "strings"

// Guest is someone who stays.
type Guest struct {
	First, Last string
	Stays       int
}

// DisplayName is how the front desk lists a guest.
func (g Guest) DisplayName() string { return strings.ToUpper(g.Last) + ", " + g.First }

// Tier is the loyalty level.
func (g Guest) Tier() string {
	if g.Stays >= 10 {
		return "gold"
	}
	return ""
}

// NormalEmail is an address as it is stored.
func NormalEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// Folio is a guest's bill.
type Folio struct{ charges, paid int }

// Charge adds to the bill.
func (f *Folio) Charge(cents int) { f.charges += cents }

// Pay records a payment.
func (f *Folio) Pay(cents int) { f.paid += cents }

// Balance is what is still owed.
func (f *Folio) Balance() int { return f.charges - f.paid }
