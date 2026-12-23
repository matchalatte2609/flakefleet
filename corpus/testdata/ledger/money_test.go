package ledger

import (
	"slices"
	"testing"
	"time"
)

func TestAmountsOfOneCurrencyAdd(t *testing.T) {
	got, err := Money{150, "EUR"}.Add(Money{275, "EUR"})
	if err != nil || got.Units != 425 {
		t.Errorf("Add = %v, %v", got, err)
	}
}

func TestMixedCurrenciesRefused(t *testing.T) {
	if _, err := (Money{1, "EUR"}).Add(Money{1, "USD"}); err == nil {
		t.Error("euros were added to dollars")
	}
}

func TestAmountShowsTwoDecimals(t *testing.T) {
	if got := (Money{1205, "EUR"}).String(); got != "12.05 EUR" {
		t.Errorf("String = %q", got)
	}
}

func TestSmallRefundKeepsItsSign(t *testing.T) {
	if got := (Money{-150, "EUR"}).String(); got != "-1.50 EUR" {
		t.Errorf("String = %q, want %q", got, "-1.50 EUR")
	}
}

func TestBillSplitsEvenly(t *testing.T) {
	if got := Split(900, 3); !slices.Equal(got, []int{300, 300, 300}) {
		t.Errorf("Split = %v", got)
	}
}

func TestBillSplitLosesNoCents(t *testing.T) {
	total := 0
	for _, share := range Split(1000, 3) {
		total += share
	}
	if total != 1000 {
		t.Errorf("shares add up to %d, want 1000", total)
	}
}

func TestZeroRatedSaleHasNoVAT(t *testing.T) {
	if got := VATIncluded(5000, 0); got != 0 {
		t.Errorf("VATIncluded = %d", got)
	}
}

func TestVATExtractedFromGross(t *testing.T) {
	if got := VATIncluded(12000, 20); got != 2000 {
		t.Errorf("VATIncluded = %d, want 2000", got)
	}
}

func TestFullYearInterest(t *testing.T) {
	if got := Interest(1_000_000, 250, 365); got != 25000 {
		t.Errorf("Interest = %d", got)
	}
}

func TestSmallBalanceEarnsInterest(t *testing.T) {
	if got := Interest(399, 2500, 365); got != 99 {
		t.Errorf("Interest = %d, want 99", got)
	}
	if got := Interest(39_999, 1, 3650); got != 39 {
		t.Errorf("Interest = %d, want 39", got)
	}
}

func TestCurrencyCodeUppercased(t *testing.T) {
	if got, ok := ParseCurrency(" chf "); !ok || got != "CHF" {
		t.Errorf("ParseCurrency = %q, %v", got, ok)
	}
}

func TestLongCurrencyCodeRefused(t *testing.T) {
	if got, ok := ParseCurrency("EURO"); ok {
		t.Errorf("ParseCurrency = %q", got)
	}
}

func TestExchangeRateFeedIsFresh(t *testing.T) {
	if got := FeedAge(); got >= 5940*time.Millisecond {
		t.Errorf("newest rate is %v old, limit is 5.94s", got)
	}
}

func TestWholeAmountShowsZeroCents(t *testing.T) {
	if got := (Money{700, "GBP"}).String(); got != "7.00 GBP" {
		t.Errorf("String = %q", got)
	}
}

func TestOnePersonPaysTheWholeBill(t *testing.T) {
	if got := Split(1234, 1); !slices.Equal(got, []int{1234}) {
		t.Errorf("Split = %v", got)
	}
}

func TestHalfYearInterest(t *testing.T) {
	if got := Interest(7_300_000, 100, 182); got != 36400 {
		t.Errorf("Interest = %d", got)
	}
}

func TestZeroRateEarnsNothing(t *testing.T) {
	if got := Interest(1_000_000, 0, 365); got != 0 {
		t.Errorf("Interest = %d", got)
	}
}
