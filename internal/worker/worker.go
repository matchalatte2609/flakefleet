package worker

import (
	"context"
	"log/slog"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/matchalatte2609/flakefleet/internal/core"
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

// Worker claims shards from the coordinator, runs their tests one at a time and
// reports each result. It does not send heartbeats yet.
type Worker struct {
	ID     core.WorkerID
	Client pb.CoordinatorServiceClient
	Runner core.Runner
	Clock  core.Clock
	// RetryDelay is how long to wait after a failed call to the coordinator.
	RetryDelay time.Duration
}

// Run works until ctx ends.
func (w *Worker) Run(ctx context.Context) {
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
	for _, t := range shard.GetTests() {
		result, err := w.Runner.Run(ctx, binary, core.Test{
			ID:      core.TestID(t.GetTestId()),
			Name:    t.GetName(),
			Timeout: t.GetTimeout().AsDuration(),
			Env:     t.GetEnv(),
		})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			// There is no outcome to report, so the test stays leased.
			slog.Error("could not run test", "test", t.GetName(), "error", err)
			continue
		}
		if !w.report(ctx, shard.GetLease(), result) {
			return
		}
	}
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
