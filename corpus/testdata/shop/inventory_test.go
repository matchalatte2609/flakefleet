package shop

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestInventoryReserveReducesStock(t *testing.T) {
	in := NewInventory(map[string]int{"mug": 5})
	if err := in.Reserve("mug", 2); err != nil || in.Count("mug") != 3 {
		t.Errorf("Reserve: %v, %d left", err, in.Count("mug"))
	}
}

func TestInventoryRefusesOversell(t *testing.T) {
	in := NewInventory(map[string]int{"mug": 1})
	if err := in.Reserve("mug", 2); !errors.Is(err, errOutOfStock) {
		t.Errorf("Reserve = %v", err)
	}
}

func TestInventoryReleaseRestoresStock(t *testing.T) {
	in := NewInventory(map[string]int{"mug": 0})
	in.Release("mug", 4)
	if got := in.Count("mug"); got != 4 {
		t.Errorf("Count = %d", got)
	}
}

func TestInventoryConcurrentReservations(t *testing.T) {
	in := NewInventory(map[string]int{"mug": 100})
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			if err := in.Reserve("mug", 1); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := in.Count("mug"); got != 0 {
		t.Errorf("Count = %d", got)
	}
}

func TestInventoryHoldLapsesAfterDeadline(t *testing.T) {
	hold := Hold{Expires: time.Now().Add(2 * time.Second)}
	time.Sleep(2100 * time.Millisecond)
	if !hold.Lapsed(time.Now()) {
		t.Error("the hold is still active")
	}
}
