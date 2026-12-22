package core_test

import (
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

func TestFakeClock(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := core.NewFakeClock(start)
	ch := clock.After(15 * time.Second)

	clock.Advance(14 * time.Second)
	select {
	case <-ch:
		t.Fatal("fired early")
	default:
	}

	clock.Advance(time.Second)
	select {
	case got := <-ch:
		if want := start.Add(15 * time.Second); !got.Equal(want) {
			t.Errorf("fired with %v, want %v", got, want)
		}
	default:
		t.Fatal("did not fire when due")
	}
}
