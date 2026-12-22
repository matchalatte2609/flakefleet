package core_test

import (
	"slices"
	"testing"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

func TestDecide(t *testing.T) {
	const (
		p = core.OutcomePassed
		f = core.OutcomeFailed
		o = core.OutcomeTimedOut
	)
	tests := []struct {
		name     string
		outcomes []core.Outcome
		budget   int
		want     core.TestState
	}{
		{"not run yet", nil, 5, core.StateQueued},
		{"clean pass", []core.Outcome{p}, 5, core.StatePassed},
		{"first failure reruns", []core.Outcome{f}, 5, core.StateQueued},
		{"pass after failure", []core.Outcome{f, p}, 5, core.StateFlaky},
		{"pass after timeout", []core.Outcome{o, p}, 5, core.StateFlaky},
		{"pass on the last rerun", []core.Outcome{f, f, p}, 2, core.StateFlaky},
		{"one rerun left", []core.Outcome{f, f}, 2, core.StateQueued},
		{"budget used up", []core.Outcome{f, f, f}, 2, core.StateFailed},
		{"ends on a timeout", []core.Outcome{f, o}, 1, core.StateTimedOut},
		{"ends on a failure", []core.Outcome{o, f}, 1, core.StateFailed},
		{"no reruns", []core.Outcome{f}, 0, core.StateFailed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := core.Decide(tc.outcomes, tc.budget); got != tc.want {
				t.Errorf("Decide(%v, %d) = %s, want %s", tc.outcomes, tc.budget, got, tc.want)
			}
		})
	}
}

func TestCanBecome(t *testing.T) {
	all := []core.TestState{
		core.StateQueued, core.StateLeased, core.StatePassed,
		core.StateFailed, core.StateFlaky, core.StateTimedOut,
	}
	allowed := map[core.TestState][]core.TestState{
		core.StateQueued: {core.StateLeased},
		core.StateLeased: {
			core.StateQueued, core.StatePassed, core.StateFailed,
			core.StateFlaky, core.StateTimedOut,
		},
	}
	for _, from := range all {
		for _, to := range all {
			want := slices.Contains(allowed[from], to)
			if got := from.CanBecome(to); got != want {
				t.Errorf("%s.CanBecome(%s) = %t, want %t", from, to, got, want)
			}
		}
	}
}
