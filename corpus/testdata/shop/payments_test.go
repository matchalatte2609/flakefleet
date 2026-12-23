package shop

import (
	"errors"
	"testing"
	"time"
)

func TestCardNumberPassesChecksum(t *testing.T) {
	if !ValidCard("4242 4242 4242 4242") {
		t.Error("a valid card was rejected")
	}
}

func TestPaymentDeclinesInvalidCard(t *testing.T) {
	var s Sandbox
	if err := s.Capture("k1", "1234", 500); !errors.Is(err, errDeclined) {
		t.Errorf("Capture = %v", err)
	}
}

func TestPaymentCaptureAgainstSandbox(t *testing.T) {
	var s Sandbox
	if err := s.Capture("k1", "4242424242424242", 500); err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if got := s.Total(); got != 500 {
		t.Errorf("Total = %d", got)
	}
}

func TestPaymentRetryDelayStaysWithinBudget(t *testing.T) {
	if got := Backoff(1); got >= 240*time.Millisecond {
		t.Errorf("first retry waits %v, budget is 240ms", got)
	}
}

func TestPaymentRetryDelayGrows(t *testing.T) {
	for n := range 5 {
		if a, b := Backoff(n), Backoff(n+1); b <= a {
			t.Errorf("retry %d waits %v, retry %d waits %v", n, a, n+1, b)
		}
	}
}
