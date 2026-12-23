package shop

import (
	"errors"
	"math/rand/v2"
	"strings"
	"time"
)

var (
	errDeclined = errors.New("card declined")
	errGateway  = errors.New("gateway did not answer in time")
)

// ValidCard checks a card number with the Luhn sum.
func ValidCard(number string) bool {
	number = strings.ReplaceAll(number, " ", "")
	sum := 0
	for i := range len(number) {
		d := int(number[len(number)-1-i] - '0')
		if d < 0 || d > 9 {
			return false
		}
		if i%2 == 1 {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return len(number) >= 12 && sum%10 == 0
}

// Sandbox is a stand-in for the payment provider's test environment.
type Sandbox struct{ captured map[string]int }

// Capture takes a payment once per key.
func (s *Sandbox) Capture(key, card string, amount int) error {
	if !ValidCard(card) {
		return errDeclined
	}
	if rand.IntN(100) < 5 {
		return errGateway
	}
	if s.captured == nil {
		s.captured = map[string]int{}
	}
	s.captured[key] = amount
	return nil
}

// Total is all the money captured.
func (s *Sandbox) Total() int {
	total := 0
	for _, amount := range s.captured {
		total += amount
	}
	return total
}

// Backoff is how long to wait before retry number n.
func Backoff(n int) time.Duration {
	return time.Duration(100<<n)*time.Millisecond + rand.N(50*time.Millisecond)
}
