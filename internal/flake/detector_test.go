package flake_test

import (
	"testing"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/flake"
)

func TestDetectors(t *testing.T) {
	const (
		pass = core.OutcomePassed
		fail = core.OutcomeFailed
		out  = core.OutcomeTimedOut
	)
	type outcomes = []core.Outcome
	tests := []struct {
		name           string
		current, prior outcomes
		budget         int
		rerun, history core.TestState
	}{
		{"nothing ran", nil, outcomes{pass, fail}, 5, core.StateQueued, core.StateQueued},
		{"clean pass", outcomes{pass}, nil, 5, core.StatePassed, core.StatePassed},
		{"clean pass, passed before", outcomes{pass}, outcomes{pass}, 5, core.StatePassed, core.StatePassed},
		{"pass after failure", outcomes{fail, pass}, nil, 5, core.StateFlaky, core.StateFlaky},
		{"pass after timeout", outcomes{out, pass}, nil, 5, core.StateFlaky, core.StateFlaky},
		{"pass, failed before", outcomes{pass}, outcomes{fail}, 5, core.StatePassed, core.StateFlaky},
		{"pass, timed out before", outcomes{pass}, outcomes{out}, 5, core.StatePassed, core.StateFlaky},
		{"first failure", outcomes{fail}, nil, 5, core.StateQueued, core.StateQueued},
		{"first failure, passed before", outcomes{fail}, outcomes{pass}, 5, core.StateQueued, core.StateQueued},
		{"budget used up", outcomes{fail, fail}, outcomes{fail}, 1, core.StateFailed, core.StateFailed},
		{"budget used up, passed before", outcomes{fail, fail}, outcomes{pass}, 1, core.StateFailed, core.StateFlaky},
		{"timeouts to the end", outcomes{out, out}, outcomes{out}, 1, core.StateTimedOut, core.StateTimedOut},
		{"timeouts, passed before", outcomes{out, out}, outcomes{pass}, 1, core.StateTimedOut, core.StateFlaky},
		{"no reruns", outcomes{fail}, nil, 0, core.StateFailed, core.StateFailed},
		{"no reruns, both before", outcomes{fail}, outcomes{pass, fail}, 0, core.StateFailed, core.StateFlaky},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (flake.Rerun{}).Decide(tt.current, tt.prior, tt.budget); got != tt.rerun {
				t.Errorf("Rerun = %s, want %s", got, tt.rerun)
			}
			if got := (flake.History{}).Decide(tt.current, tt.prior, tt.budget); got != tt.history {
				t.Errorf("History = %s, want %s", got, tt.history)
			}
		})
	}
}
