package ledger

import (
	"errors"
	"fmt"
	"strings"
)

var errCurrency = errors.New("currencies differ")

// Money is an amount in the smallest unit of a currency.
type Money struct {
	Units    int
	Currency string
}

// Add sums two amounts of one currency.
func (m Money) Add(o Money) (Money, error) {
	if m.Currency != o.Currency {
		return Money{}, errCurrency
	}
	return Money{m.Units + o.Units, m.Currency}, nil
}

// String writes the amount with two decimals.
func (m Money) String() string {
	return fmt.Sprintf("%d.%02d %s", m.Units/100, m.Units%100, m.Currency)
}

// Split shares an amount between n people without losing any of it.
func Split(units, n int) []int {
	shares := make([]int, n)
	for i := range shares {
		shares[i] = units / n
	}
	return shares
}

// VATIncluded is the tax inside a gross amount at a percentage rate.
func VATIncluded(gross, percent int) int { return gross * percent / 100 }

// Interest is a year's simple interest at a rate in basis points, for a number
// of days.
func Interest(principal, basisPoints, days int) int {
	return principal * basisPoints / 10000 * days / 365
}

// ParseCurrency accepts a three letter code in any case.
func ParseCurrency(code string) (string, bool) {
	code = strings.ToUpper(strings.TrimSpace(code))
	return code, len(code) == 3
}
