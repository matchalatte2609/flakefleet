// Package smoke is the one-test suite used to try flakefleet end to end.
package smoke

import "testing"

func TestHello(t *testing.T) { t.Log("hello from a worker") }
