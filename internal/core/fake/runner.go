package fake

import (
	"context"
	"fmt"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// Runner is a core.Runner that runs nothing and returns scripted outcomes.
type Runner struct {
	// BinaryPath is the only binary the runner knows.
	BinaryPath string
	// Outcomes maps a test name to how it ends.
	Outcomes map[string]core.Outcome
}

var _ core.Runner = Runner{}

// Run implements core.Runner.
func (r Runner) Run(ctx context.Context, binary core.Binary, test core.Test) (core.Result, error) {
	if err := ctx.Err(); err != nil {
		return core.Result{}, err
	}
	outcome, ok := r.Outcomes[test.Name]
	if binary.Path != r.BinaryPath || !ok {
		return core.Result{}, fmt.Errorf("test %q in %q: %w", test.Name, binary.Path, core.ErrNotFound)
	}
	return core.Result{TestID: test.ID, Outcome: outcome, Output: []byte(outcome)}, nil
}
