package flake

import (
	"slices"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// Rerun judges a test by this run alone: a failed test is rerun until it passes,
// which makes it FLAKY, or has used up its rerun budget.
type Rerun struct{}

// History reruns a test as Rerun does, and also judges its final state by the
// outcomes it had in other runs at the same binary hash. A test that has passed
// and failed across them is FLAKY, even if this run only saw one of the two.
type History struct{}

var (
	_ core.Detector = Rerun{}
	_ core.Detector = History{}
)

// Decide implements core.Detector. It ignores prior.
func (Rerun) Decide(current, _ []core.Outcome, rerunBudget int) core.TestState {
	return core.Decide(current, rerunBudget)
}

// Decide implements core.Detector.
func (History) Decide(current, prior []core.Outcome, rerunBudget int) core.TestState {
	state := core.Decide(current, rerunBudget)
	// History never cuts the reruns short, so that a run stays comparable to others.
	if state == core.StateQueued {
		return state
	}
	passed := func(o core.Outcome) bool { return o == core.OutcomePassed }
	// A timeout counts as a failure.
	failed := func(o core.Outcome) bool { return o != core.OutcomePassed }
	if (slices.ContainsFunc(current, passed) || slices.ContainsFunc(prior, passed)) &&
		(slices.ContainsFunc(current, failed) || slices.ContainsFunc(prior, failed)) {
		return core.StateFlaky
	}
	return state
}
