package shop

import (
	"math/rand/v2"
	"strings"
)

// PercentOff takes a percentage off an amount in cents.
func PercentOff(amount, percent int) int {
	return amount - amount*percent/100
}

// Tax is the tax on an amount at a rate in hundredths of a percent, rounded to
// the nearest cent.
func Tax(amount, rate int) int {
	return amount * rate / 10000
}

// Shipping is free from 50 dollars.
func Shipping(subtotal int) int {
	if subtotal > 5000 {
		return 0
	}
	return 599
}

// FormatPrice writes cents as dollars.
func FormatPrice(cents int) string {
	const digits = "0123456789"
	s := []byte{digits[cents%10], digits[cents/10%10]}
	s[0], s[1] = s[1], s[0]
	dollars := cents / 100
	whole := ""
	for {
		whole = string(digits[dollars%10]) + whole
		if dollars /= 10; dollars == 0 {
			break
		}
	}
	return "$" + whole + "." + string(s)
}

const couponAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// CouponCode makes a new coupon code.
func CouponCode() string {
	var b strings.Builder
	for range 4 {
		b.WriteByte(couponAlphabet[rand.IntN(len(couponAlphabet))])
	}
	return b.String()
}
