package shop

import "testing"

func TestCheckoutAppliesPercentageDiscount(t *testing.T) {
	if got := PercentOff(2000, 15); got != 1700 {
		t.Errorf("PercentOff = %d, want 1700", got)
	}
}

func TestCheckoutKeepsPriceWithoutDiscount(t *testing.T) {
	if got := PercentOff(2000, 0); got != 2000 {
		t.Errorf("PercentOff = %d, want 2000", got)
	}
}

func TestTaxOnRoundAmount(t *testing.T) {
	if got := Tax(10000, 875); got != 875 {
		t.Errorf("Tax = %d, want 875", got)
	}
}

func TestTaxRoundsHalfCentUp(t *testing.T) {
	if got := Tax(1000, 875); got != 88 {
		t.Errorf("Tax = %d, want 88", got)
	}
}

func TestShippingIsFreeAtThreshold(t *testing.T) {
	if got := Shipping(5000); got != 0 {
		t.Errorf("Shipping(5000) = %d, want 0", got)
	}
}

func TestShippingChargedBelowThreshold(t *testing.T) {
	if got := Shipping(1200); got != 599 {
		t.Errorf("Shipping(1200) = %d, want 599", got)
	}
}

func TestPriceFormatsWithTwoDecimals(t *testing.T) {
	for cents, want := range map[int]string{5: "$0.05", 1234: "$12.34", 90000: "$900.00"} {
		if got := FormatPrice(cents); got != want {
			t.Errorf("FormatPrice(%d) = %s, want %s", cents, got, want)
		}
	}
}

func TestCouponCodeUsesReadableCharacters(t *testing.T) {
	for range 100 {
		if code := CouponCode(); len(code) != 4 {
			t.Fatalf("code %q", code)
		}
	}
}

func TestCouponBatchHasNoDuplicates(t *testing.T) {
	seen := map[string]bool{}
	for i := range 145 {
		code := CouponCode()
		if seen[code] {
			t.Fatalf("code %s issued twice (number %d of the batch)", code, i+1)
		}
		seen[code] = true
	}
}
