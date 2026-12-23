package worker

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/matchalatte2609/flakefleet/internal/core"
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

// Worker claims shards from the coordinator, runs their tests in a pool of
// goroutines and reports each result. It claims the next shard once the whole of
// this one is done. While it works on a shard it sends heartbeats, three to each
// lease duration, and drops the shard if the lease is lost.
type Worker struct {
	ID     core.WorkerID
	Client pb.CoordinatorServiceClient
	Runner core.Runner
	Clock  core.Clock
	// RetryDelay is how long to wait after a failed call to the coordinator.
	RetryDelay time.Duration
	// Parallel is how many tests run at once, so Runner must be safe for
	// concurrent use if it is above 1. Zero or less means 1, which runs the
	// tests in the order the shard gives them.
	Parallel int

	killed atomic.Bool
	stop   context.CancelFunc
}

// Killed reports whether the coordinator told the worker to die, which ends Run.
// The caller should exit as after a crash, so that it is started again.
func (w *Worker) Killed() bool { return w.killed.Load() }

// die stops the worker where it is: running tests are killed and nothing more is
// reported, so the lease runs out as it would after a crash.
func (w *Worker) die() {
	w.killed.Store(true)
	w.stop()
}

// Run works until ctx ends or the coordinator tells the worker to die.
func (w *Worker) Run(ctx context.Context) {
	ctx, w.stop = context.WithCancel(ctx)
	defer w.stop()
	for ctx.Err() == nil {
		resp, err := w.Client.Claim(ctx, &pb.ClaimRequest{WorkerId: string(w.ID)})
		switch {
		case err != nil:
			if ctx.Err() == nil {
				slog.Warn("claim failed", "error", err)
				w.wait(ctx, w.RetryDelay)
			}
		case resp.GetShard() == nil:
			w.wait(ctx, resp.GetRetryAfter().AsDuration())
		default:
			w.runShard(ctx, resp.GetShard())
		}
	}
}

func (w *Worker) runShard(ctx context.Context, shard *pb.Shard) {
	binary := core.Binary{Path: shard.GetBinaryPath(), Hash: shard.GetBinaryHash()}
	// Ties the calls and test runs of this shard to the trace of its run.
	ctx = propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{"traceparent": shard.GetTraceParent()})
	// Dropping the shard kills the tests that are running and skips the rest.
	shardCtx, drop := context.WithCancel(ctx)
	defer drop()

	var heart sync.WaitGroup
	if every := shard.GetLeaseDuration().AsDuration() / 3; every > 0 {
		heart.Go(func() { w.heartbeat(shardCtx, shard.GetLease(), every, drop) })
	}

	tests := make(chan *pb.Test)
	var pool sync.WaitGroup
	for range min(max(w.Parallel, 1), len(shard.GetTests())) {
		pool.Go(func() {
			for t := range tests {
				if shardCtx.Err() == nil && !w.runTest(ctx, shardCtx, shard.GetLease(), binary, t) {
					drop()
				}
			}
		})
	}
	for _, t := range shard.GetTests() {
		tests <- t
	}
	close(tests)
	pool.Wait()
	drop()
	heart.Wait()
}

// heartbeat renews the lease until ctx ends, and calls drop if the lease is lost.
func (w *Worker) heartbeat(ctx context.Context, lease *pb.Lease, every time.Duration, drop func()) {
	for {
		select {
		case <-w.Clock.After(every):
		case <-ctx.Done():
			return
		}
		callCtx, cancel := context.WithTimeout(ctx, every)
		resp, err := w.Client.Heartbeat(callCtx, &pb.HeartbeatRequest{WorkerId: string(w.ID), Lease: lease})
		cancel()
		switch {
		case err != nil:
			// The next one may still arrive in time.
			if ctx.Err() == nil {
				slog.Warn("heartbeat failed", "shard_id", lease.GetShardId(), "error", err)
			}
		case resp.GetDie():
			w.die()
			return
		case !resp.GetLeaseHeld():
			drop()
			return
		}
	}
}

// runTest runs one test under shardCtx and reports it under ctx, so that a
// finished result is still sent after the shard is dropped. It returns false
// when the worker should drop the shard.
func (w *Worker) runTest(ctx, shardCtx context.Context, lease *pb.Lease, binary core.Binary, t *pb.Test) bool {
	result, err := w.Runner.Run(shardCtx, binary, core.Test{
		ID:      core.TestID(t.GetTestId()),
		Name:    t.GetName(),
		Timeout: t.GetTimeout().AsDuration(),
		Env:     t.GetEnv(),
	})
	if err != nil {
		// There is no outcome to report, so the test stays leased.
		if shardCtx.Err() == nil {
			slog.Error("could not run test", "test", t.GetName(), "error", err)
		}
		return true
	}
	if ctx.Err() != nil {
		return true
	}
	return w.report(ctx, lease, result)
}

// report sends one result, retrying while the failure may be temporary. It
// returns false when the worker should drop the shard.
func (w *Worker) report(ctx context.Context, lease *pb.Lease, result core.Result) bool {
	req := &pb.ReportRequest{WorkerId: string(w.ID), Lease: lease, Results: []*pb.Result{{
		TestId:   string(result.TestID),
		Outcome:  outcomes[result.Outcome],
		Duration: durationpb.New(result.Duration),
		Output:   result.Output,
	}}}
	for ctx.Err() == nil {
		resp, err := w.Client.Report(ctx, req)
		if err == nil {
			if resp.GetDie() {
				w.die()
				return false
			}
			return len(resp.GetReceipts()) == 1 && resp.GetReceipts()[0] != pb.Receipt_RECEIPT_STALE
		}
		slog.Warn("report failed", "test_id", result.TestID, "error", err)
		if code := status.Code(err); code == codes.InvalidArgument || code == codes.NotFound {
			return false
		}
		w.wait(ctx, w.RetryDelay)
	}
	return false
}

func (w *Worker) wait(ctx context.Context, d time.Duration) {
	select {
	case <-w.Clock.After(d):
	case <-ctx.Done():
	}
}

var outcomes = map[core.Outcome]pb.Outcome{
	core.OutcomePassed:   pb.Outcome_OUTCOME_PASSED,
	core.OutcomeFailed:   pb.Outcome_OUTCOME_FAILED,
	core.OutcomeTimedOut: pb.Outcome_OUTCOME_TIMED_OUT,
}
