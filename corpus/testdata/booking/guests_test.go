package booking

import (
	"testing"
	"time"
)

func TestGuestNameFormatted(t *testing.T) {
	if got := (Guest{First: "Ada", Last: "Byron"}).DisplayName(); got != "BYRON, Ada" {
		t.Errorf("DisplayName = %q", got)
	}
}

func TestLoyaltyTierAfterTenStays(t *testing.T) {
	if got := (Guest{Stays: 10}).Tier(); got != "gold" {
		t.Errorf("Tier = %q", got)
	}
}

func TestNewGuestHasNoTier(t *testing.T) {
	if got := (Guest{Stays: 1}).Tier(); got != "" {
		t.Errorf("Tier = %q", got)
	}
}

func TestEmailNormalised(t *testing.T) {
	if got := NormalEmail(" Ada@Example.ORG "); got != "ada@example.org" {
		t.Errorf("NormalEmail = %q", got)
	}
}

func TestFolioBalanceAfterPayment(t *testing.T) {
	var f Folio
	f.Charge(12000)
	f.Pay(5000)
	if got := f.Balance(); got != 7000 {
		t.Errorf("Balance = %d", got)
	}
}

func TestWaitlistOffersEarliestGuest(t *testing.T) {
	asked := day(time.April, 1)
	list := []Waiting{{Name: "Ada", Asked: asked}, {Name: "Grace", Asked: asked}}
	if got := NextWaiting(list); got.Name != "Ada" {
		t.Errorf("offered to %s, want Ada", got.Name)
	}
}

func TestNightAuditPostsEveryFolio(t *testing.T) {
	folios := []*Folio{{}, {}, {}}
	NightAudit(folios, 9000, 400*time.Millisecond)
	for i, f := range folios {
		if f.Balance() != 9000 {
			t.Errorf("folio %d owes %d", i, f.Balance())
		}
	}
}
