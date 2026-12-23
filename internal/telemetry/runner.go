package telemetry

import (
	"context"

	"go.opentelemetry.io/otel/attribute"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// Runner measures and traces each execution that next runs. Its span is a child
// of the span in the context, which for a worker is the request that submitted
// the run.
func (t *Telemetry) Runner(next core.Runner) core.Runner {
	return &runner{next: next, t: t}
}

type runner struct {
	next core.Runner
	t    *Telemetry
}

// Run implements core.Runner.
func (r *runner) Run(ctx context.Context, binary core.Binary, test core.Test) (core.Result, error) {
	ctx, span := r.t.tracer.Start(ctx, "test.run")
	span.SetAttributes(
		attribute.String("flakefleet.test.id", string(test.ID)),
		attribute.String("flakefleet.test.name", test.Name),
	)
	r.t.metrics.testsRunning.Inc()
	defer r.t.metrics.testsRunning.Dec()

	result, err := r.next.Run(ctx, binary, test)
	switch {
	case err == nil:
		span.SetAttributes(attribute.String("flakefleet.outcome", string(result.Outcome)))
		r.t.metrics.testDuration.WithLabelValues(outcomeLabel(result.Outcome)).Observe(result.Duration.Seconds())
	// A cancelled run is a dropped shard or a stopping worker, not a fault.
	case ctx.Err() == nil:
		r.t.metrics.testErrors.Inc()
	}
	end(span, err)
	return result, err
}
