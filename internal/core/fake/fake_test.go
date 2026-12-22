package fake_test

import (
	"testing"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/coretest"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
)

func TestStore(t *testing.T) {
	coretest.TestStore(t, func(_ *testing.T, clock core.Clock, detector core.Detector) core.Store {
		return fake.NewStore(clock, detector)
	})
}

func TestEvents(t *testing.T) {
	coretest.TestEvents(t, func(*testing.T) core.Events { return fake.NewEvents() })
}

func TestRunner(t *testing.T) {
	coretest.TestRunner(t, fake.Runner{
		BinaryPath: "sample.test",
		Outcomes: map[string]core.Outcome{
			coretest.PassingTest: core.OutcomePassed,
			coretest.FailingTest: core.OutcomeFailed,
			coretest.HangingTest: core.OutcomeTimedOut,
		},
	}, core.Binary{Path: "sample.test", Hash: "hash-1"})
}
