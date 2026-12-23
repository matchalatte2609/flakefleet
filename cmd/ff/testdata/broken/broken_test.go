// Package broken holds one test that always fails, with a message to look for.
package broken

import "testing"

func TestTotal(t *testing.T) {
	if total := 2 + 2; total != 5 {
		t.Errorf("total = %d, want 5", total)
	}
}
