package courier

import (
	"strings"
	"testing"
)

func TestSmallParcelPostage(t *testing.T) {
	if got, err := Postage(300); err != nil || got != 450 {
		t.Errorf("Postage = %d, %v", got, err)
	}
}

func TestMediumParcelPostage(t *testing.T) {
	if got, _ := Postage(3000); got != 900 {
		t.Errorf("Postage = %d, want 900", got)
	}
}

func TestOneKilogramIsStillSmall(t *testing.T) {
	if got, _ := Postage(1000); got != 450 {
		t.Errorf("Postage = %d, want 450", got)
	}
}

func TestWeightlessParcelRefused(t *testing.T) {
	if _, err := Postage(0); err == nil {
		t.Error("a parcel of no weight was priced")
	}
}

func TestBulkyParcelBilledByVolume(t *testing.T) {
	p := Parcel{Grams: 200, Length: 60, Width: 40, Height: 30}
	if got := Billable(p); got <= 200 {
		t.Errorf("Billable = %d", got)
	}
}

func TestVolumetricWeightUsesCarrierDivisor(t *testing.T) {
	p := Parcel{Length: 50, Width: 40, Height: 30}
	if got := VolumetricGrams(p); got != 12000 {
		t.Errorf("VolumetricGrams = %d, want 12000", got)
	}
}

func TestDenseParcelBilledByWeight(t *testing.T) {
	p := Parcel{Grams: 9000, Length: 10, Width: 10, Height: 10}
	if got := Billable(p); got != 9000 {
		t.Errorf("Billable = %d", got)
	}
}

func TestTrackingNumberHasPrefix(t *testing.T) {
	if got := Tracking(42); !strings.HasPrefix(got, "CR00000042") {
		t.Errorf("Tracking = %q", got)
	}
}

func TestCheckDigitOfSimpleNumber(t *testing.T) {
	if got := CheckDigit("1"); got != 7 {
		t.Errorf("CheckDigit = %d, want 7", got)
	}
}

func TestCheckDigitIsSingleDigit(t *testing.T) {
	if got := Tracking(0); len(got) != 11 {
		t.Errorf("Tracking = %q, want 11 characters", got)
	}
}

func TestLongParcelGoesByVan(t *testing.T) {
	if !Oversize(Parcel{Length: 120, Width: 10, Height: 10}) {
		t.Error("a long parcel was not oversize")
	}
}

func TestParcelScanRecordedOnFirstRead(t *testing.T) {
	if !ScanLabel() {
		t.Error("the label was not read")
	}
}

func TestCustomsCheckSkipsSmallParcel(t *testing.T) {
	if Inspect() {
		t.Error("a small parcel was held for inspection")
	}
}

func TestMetreLongParcelFitsTheVanLimit(t *testing.T) {
	if Oversize(Parcel{Length: 100, Width: 10, Height: 10}) {
		t.Error("a parcel of one metre was oversize")
	}
}
