package worker_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/worker"
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

// doomed hands out one shard of two tests and answers the first report with an
// order to die.
type doomed struct {
	pb.CoordinatorServiceClient
	reports int
}

func (d *doomed) Claim(context.Context, *pb.ClaimRequest, ...grpc.CallOption) (*pb.ClaimResponse, error) {
	return &pb.ClaimResponse{Shard: &pb.Shard{
		Lease:         &pb.Lease{ShardId: "1", Attempt: 1},
		LeaseDuration: durationpb.New(time.Hour),
		Tests:         []*pb.Test{{TestId: "1", Name: "TestA"}, {TestId: "2", Name: "TestB"}},
	}}, nil
}

func (d *doomed) Report(context.Context, *pb.ReportRequest, ...grpc.CallOption) (*pb.ReportResponse, error) {
	d.reports++
	return &pb.ReportResponse{Receipts: []pb.Receipt{pb.Receipt_RECEIPT_RECORDED}, Die: true}, nil
}

func TestWorkerDiesWhenTold(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := &doomed{}
	w := &worker.Worker{
		ID: "w1", Client: client, Clock: core.SystemClock{},
		Runner: fake.Runner{Outcomes: map[string]core.Outcome{"TestA": core.OutcomePassed, "TestB": core.OutcomePassed}},
	}
	w.Run(ctx)
	if ctx.Err() != nil || !w.Killed() || client.reports != 1 {
		t.Errorf("killed %t after %d reports, context %v", w.Killed(), client.reports, ctx.Err())
	}
}
