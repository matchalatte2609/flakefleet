package core

import "slices"

// TestState is where one test of one run stands.
type TestState string

// The test states. PASSED, FAILED, FLAKY and TIMED_OUT are final.
const (
	StateQueued   TestState = "QUEUED"
	StateLeased   TestState = "LEASED"
	StatePassed   TestState = "PASSED"
	StateFailed   TestState = "FAILED"
	StateFlaky    TestState = "FLAKY"
	StateTimedOut TestState = "TIMED_OUT"
)

// Final reports whether the state can no longer change.
func (s TestState) Final() bool {
	switch s {
	case StatePassed, StateFailed, StateFlaky, StateTimedOut:
		return true
	default:
		return false
	}
}

// CanBecome reports whether a test may move from s to next.
func (s TestState) CanBecome(next TestState) bool {
	switch s {
	case StateQueued:
		return next == StateLeased
	case StateLeased:
		// Back to QUEUED when the lease expires or the test is to be rerun.
		return next == StateQueued || next.Final()
	default:
		return false
	}
}

// Outcome is how one execution of a test ended.
type Outcome string

// The outcomes of one execution.
const (
	OutcomePassed   Outcome = "PASSED"
	OutcomeFailed   Outcome = "FAILED"
	OutcomeTimedOut Outcome = "TIMED_OUT"
)

// DefaultRerunBudget is how many times a test may be rerun after its first failure.
const DefaultRerunBudget = 5

// Decide returns the state of a test from the outcomes of its executions so far,
// oldest first. QUEUED means it should run again.
//
// A pass ends the test: PASSED if nothing failed before it, otherwise FLAKY.
// A timeout counts as a failure. Once the first execution and every rerun have
// failed, the last outcome picks between FAILED and TIMED_OUT.
func Decide(outcomes []Outcome, rerunBudget int) TestState {
	if len(outcomes) == 0 {
		return StateQueued
	}
	if i := slices.Index(outcomes, OutcomePassed); i >= 0 {
		if i == 0 {
			return StatePassed
		}
		return StateFlaky
	}
	if len(outcomes) <= rerunBudget {
		return StateQueued
	}
	if outcomes[len(outcomes)-1] == OutcomeTimedOut {
		return StateTimedOut
	}
	return StateFailed
}
