package coretest

import (
	"context"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// The tests a binary given to TestRunner must hold. TestPass passes, TestFail
// fails after printing something, and TestHang never returns.
const (
	PassingTest = "TestPass"
	FailingTest = "TestFail"
	HangingTest = "TestHang"
)

// TestRunner runs the contract of core.Runner against such a binary.
func TestRunner(t *testing.T, runner core.Runner, bin core.Binary) {
	ctx := context.Background()
	for name, want := range map[string]core.Outcome{
		PassingTest: core.OutcomePassed,
		FailingTest: core.OutcomeFailed,
		HangingTest: core.OutcomeTimedOut,
	} {
		got, err := runner.Run(ctx, bin, core.Test{ID: "7", Name: name, Timeout: time.Second})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got.Outcome != want || got.TestID != "7" {
			t.Errorf("%s: outcome %s for test %q, want %s for test 7", name, got.Outcome, got.TestID, want)
		}
		if name == FailingTest && len(got.Output) == 0 {
			t.Errorf("%s: no output", name)
		}
	}

	// A go test binary exits 0 when no test matches, which must not read as a pass.
	if got, err := runner.Run(ctx, bin, core.Test{Name: "TestMissing", Timeout: time.Second}); err == nil {
		t.Errorf("missing test gave outcome %s, want an error", got.Outcome)
	}
	missing := core.Binary{Path: bin.Path + ".missing", Hash: bin.Hash}
	if got, err := runner.Run(ctx, missing, core.Test{Name: PassingTest, Timeout: time.Second}); err == nil {
		t.Errorf("missing binary gave outcome %s, want an error", got.Outcome)
	}
}
