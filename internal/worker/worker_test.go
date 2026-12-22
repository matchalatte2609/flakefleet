package worker_test

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/rpc"
	"github.com/matchalatte2609/flakefleet/internal/worker"
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

// lostReply delivers the first report but tells the worker it failed.
type lostReply struct {
	pb.CoordinatorServiceClient
	lost atomic.Bool
}

func (c *lostReply) Report(ctx context.Context, req *pb.ReportRequest, opts ...grpc.CallOption) (*pb.ReportResponse, error) {
	resp, err := c.CoordinatorServiceClient.Report(ctx, req, opts...)
	if err == nil && c.lost.CompareAndSwap(false, true) {
		return nil, status.Error(codes.Unavailable, "reply lost")
	}
	return resp, err
}

func TestWorkerRunsShards(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	store := fake.NewStore(core.SystemClock{}, core.DetectorFunc(
		func(current, _ []core.Outcome, budget int) core.TestState { return core.Decide(current, budget) }))
	events := fake.NewEvents()

	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	pb.RegisterCoordinatorServiceServer(server, rpc.NewServer(store, events, core.SystemClock{},
		rpc.Config{LeaseTTL: time.Minute, RetryAfter: time.Millisecond}))
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = conn.Close() }()

	run, err := store.CreateRun(ctx, core.RunSpec{
		Binary:      core.Binary{Path: "sample.test", Hash: "hash-1"},
		RerunBudget: 1,
		Shards:      [][]core.Test{{{Name: "TestPass"}, {Name: "TestFail"}}, {{Name: "TestHang"}}},
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	w := &worker.Worker{
		ID:     "w1",
		Client: &lostReply{CoordinatorServiceClient: pb.NewCoordinatorServiceClient(conn)},
		Runner: fake.Runner{BinaryPath: "sample.test", Outcomes: map[string]core.Outcome{
			"TestPass": core.OutcomePassed,
			"TestFail": core.OutcomeFailed,
			"TestHang": core.OutcomeTimedOut,
		}},
		Clock:      core.SystemClock{},
		RetryDelay: time.Millisecond,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()

	ch, err := events.Subscribe(ctx, run.ID, 0)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	for final := 0; final < 3; {
		event, ok := <-ch
		if !ok {
			t.Fatal("tests did not finish in time")
		}
		if event.State.Final() {
			final++
		}
	}
	cancel()
	<-done

	tests, err := store.Tests(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("Tests: %v", err)
	}
	want := []core.TestState{core.StatePassed, core.StateFailed, core.StateTimedOut}
	for i, test := range tests {
		if test.State != want[i] {
			t.Errorf("%s = %s, want %s", test.Name, test.State, want[i])
		}
	}
}
