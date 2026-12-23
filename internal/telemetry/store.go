package telemetry

import (
	"context"
	"errors"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// Store measures every call to next, and traces those that change a run. The
// result is a core.Aborter if next is one.
func (t *Telemetry) Store(next core.Store) core.Store {
	s := &store{next: next, t: t}
	if aborter, ok := next.(core.Aborter); ok {
		return &abortingStore{store: s, aborter: aborter}
	}
	return s
}

// abortingStore is a store over one that can also abort.
type abortingStore struct {
	*store
	aborter core.Aborter
}

// Abort implements core.Aborter.
func (s *abortingStore) Abort(ctx context.Context, id core.RunID) ([]core.TestStatus, error) {
	ctx, span := s.t.tracer.Start(ctx, "store.abort", trace.WithAttributes(attribute.String("flakefleet.run.id", string(id))))
	start := time.Now()
	tests, err := s.aborter.Abort(ctx, id)
	s.observe("abort", start, err)
	for _, test := range tests {
		s.t.metrics.testsFinished.WithLabelValues(string(test.State)).Inc()
	}
	span.SetAttributes(attribute.Int("flakefleet.tests", len(tests)))
	end(span, err)
	return tests, err
}

// store does not embed core.Store, so that a method added to the interface
// cannot go unmeasured without the compiler saying so.
type store struct {
	next core.Store
	t    *Telemetry
}

func (s *store) observe(operation string, start time.Time, err error) {
	result := "ok"
	switch {
	case errors.Is(err, core.ErrNoWork):
		result = "no_work"
	case errors.Is(err, core.ErrLeaseLost):
		result = "lease_lost"
	case errors.Is(err, core.ErrNotFound):
		result = "not_found"
	case err != nil:
		result = "error"
	}
	s.t.metrics.storeDuration.WithLabelValues(operation, result).Observe(since(start))
}

// CreateRun implements core.Runs.
func (s *store) CreateRun(ctx context.Context, spec core.RunSpec) (run core.Run, err error) {
	ctx, span := s.t.tracer.Start(ctx, "store.create_run")
	start := time.Now()
	run, err = s.next.CreateRun(ctx, spec)
	s.observe("create_run", start, err)
	if err == nil {
		tests := 0
		for _, shard := range spec.Shards {
			tests += len(shard)
		}
		s.t.metrics.runsCreated.Inc()
		s.t.metrics.testsCreated.Add(float64(tests))
		span.SetAttributes(attribute.String("flakefleet.run.id", string(run.ID)), attribute.Int("flakefleet.tests", tests))
	}
	end(span, err)
	return run, err
}

// Claim implements core.Queue. Only a claim that got a shard has a span, in the
// trace of the shard's run: idle workers claim too often to trace.
func (s *store) Claim(ctx context.Context, worker core.WorkerID, ttl time.Duration) (core.Shard, core.Lease, error) {
	start := time.Now()
	shard, lease, err := s.next.Claim(ctx, worker, ttl)
	s.observe("claim", start, err)
	if err != nil {
		return shard, lease, err
	}
	s.t.metrics.shardsClaimed.Inc()
	if shard.TraceParent != "" {
		ctx = propagator.Extract(ctx, propagation.MapCarrier{"traceparent": shard.TraceParent})
	}
	_, span := s.t.tracer.Start(ctx, "store.claim", trace.WithTimestamp(start), trace.WithAttributes(
		attribute.String("flakefleet.run.id", string(shard.RunID)),
		attribute.String("flakefleet.shard.id", string(shard.ID)),
		attribute.String("flakefleet.worker.id", string(worker)),
		attribute.Int64("flakefleet.attempt", lease.Attempt),
		attribute.Int("flakefleet.tests", len(shard.Tests)),
	))
	span.End()
	return shard, lease, nil
}

// Heartbeat implements core.Queue.
func (s *store) Heartbeat(ctx context.Context, lease core.Lease, ttl time.Duration) (core.Lease, error) {
	start := time.Now()
	out, err := s.next.Heartbeat(ctx, lease, ttl)
	s.observe("heartbeat", start, err)
	return out, err
}

// Record implements core.Queue, with one span for each result.
func (s *store) Record(ctx context.Context, lease core.Lease, results []core.Result) ([]core.Recorded, error) {
	spans := make([]trace.Span, len(results))
	for i, r := range results {
		_, spans[i] = s.t.tracer.Start(ctx, "store.record", trace.WithAttributes(
			attribute.String("flakefleet.test.id", string(r.TestID)),
			attribute.String("flakefleet.outcome", string(r.Outcome)),
			attribute.String("flakefleet.worker.id", string(lease.Worker)),
			attribute.Int64("flakefleet.attempt", lease.Attempt),
		))
	}
	start := time.Now()
	recorded, err := s.next.Record(ctx, lease, results)
	s.observe("record", start, err)
	for i, span := range spans {
		if err == nil && i < len(recorded) {
			r := recorded[i]
			span.SetAttributes(
				attribute.String("flakefleet.run.id", string(r.RunID)),
				attribute.String("flakefleet.receipt", string(r.Receipt)),
				attribute.String("flakefleet.state", string(r.State)),
			)
			s.t.metrics.results.WithLabelValues(string(r.Receipt), outcomeLabel(results[i].Outcome)).Inc()
			if r.Receipt == core.ReceiptRecorded && r.State.Final() {
				s.t.metrics.testsFinished.WithLabelValues(string(r.State)).Inc()
			}
		}
		end(span, err)
	}
	return recorded, err
}

// ExpireLeases implements core.Queue. It has a span only when it took something
// back.
func (s *store) ExpireLeases(ctx context.Context) ([]core.TestStatus, error) {
	start := time.Now()
	tests, err := s.next.ExpireLeases(ctx)
	s.observe("expire_leases", start, err)
	for _, test := range tests {
		s.t.metrics.testsExpired.WithLabelValues(string(test.State)).Inc()
	}
	if len(tests) > 0 || err != nil {
		_, span := s.t.tracer.Start(ctx, "store.expire_leases", trace.WithTimestamp(start),
			trace.WithAttributes(attribute.Int("flakefleet.tests", len(tests))))
		end(span, err)
	}
	return tests, err
}

// Run implements core.Runs.
func (s *store) Run(ctx context.Context, id core.RunID) (core.Run, error) {
	start := time.Now()
	run, err := s.next.Run(ctx, id)
	s.observe("run", start, err)
	return run, err
}

// Tests implements core.Runs.
func (s *store) Tests(ctx context.Context, id core.RunID) ([]core.TestStatus, error) {
	start := time.Now()
	tests, err := s.next.Tests(ctx, id)
	s.observe("tests", start, err)
	return tests, err
}

// Executions implements core.Runs.
func (s *store) Executions(ctx context.Context, id core.TestID) ([]core.Execution, error) {
	start := time.Now()
	executions, err := s.next.Executions(ctx, id)
	s.observe("executions", start, err)
	return executions, err
}

// History implements core.Runs.
func (s *store) History(ctx context.Context, binaryHash, testName string) ([]core.Outcome, error) {
	start := time.Now()
	outcomes, err := s.next.History(ctx, binaryHash, testName)
	s.observe("history", start, err)
	return outcomes, err
}

// Durations implements core.Runs.
func (s *store) Durations(ctx context.Context, binaryHash string) (map[string]time.Duration, error) {
	start := time.Now()
	durations, err := s.next.Durations(ctx, binaryHash)
	s.observe("durations", start, err)
	return durations, err
}

// outcomeLabel keeps the outcome label to its known values.
func outcomeLabel(o core.Outcome) string {
	switch o {
	case core.OutcomePassed, core.OutcomeFailed, core.OutcomeTimedOut:
		return string(o)
	default:
		return "other"
	}
}
