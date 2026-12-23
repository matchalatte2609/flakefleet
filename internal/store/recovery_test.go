package store_test

import (
	"context"
	"net"
	"slices"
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

// cutOff is the connection of a worker whose heartbeats no longer arrive. It
// keeps the receipts of what the worker reports.
type cutOff struct {
	pb.CoordinatorServiceClient
	receipts chan pb.Receipt
}

func (c cutOff) Heartbeat(context.Context, *pb.HeartbeatRequest, ...grpc.CallOption) (*pb.HeartbeatResponse, error) {
	return nil, status.Error(codes.Unavailable, "worker is gone")
}

func (c cutOff) Report(ctx context.Context, req *pb.ReportRequest, opts ...grpc.CallOption) (*pb.ReportResponse, error) {
	resp, err := c.CoordinatorServiceClient.Report(ctx, req, opts...)
	for _, r := range resp.GetReceipts() {
		c.receipts <- r
	}
	return resp, err
}

// hangsOn passes every test, but holds the named one until release is closed.
type hangsOn struct {
	name             string
	started, release chan struct{}
}

func (r hangsOn) Run(ctx context.Context, _ core.Binary, test core.Test) (core.Result, error) {
	if test.Name == r.name {
		close(r.started)
		select {
		case <-r.release:
		case <-ctx.Done():
			return core.Result{}, ctx.Err()
		}
	}
	return core.Result{TestID: test.ID, Outcome: core.OutcomePassed}, nil
}

// A worker that stops heartbeating has its unfinished tests run by another, and
// what it reports afterwards is rejected.
func TestDeadWorkersTestsFinishElsewhere(t *testing.T) {
	t.Run("memory", func(t *testing.T) {
		clock := newClock()
		recovery(t, clock, fake.NewStore(clock, rerunOnly))
	})
	t.Run("postgres", func(t *testing.T) {
		clock := newClock()
		s, _ := newDatabase(t).open(t, clock, rerunOnly)
		recovery(t, clock, s)
	})
}

func recovery(t *testing.T, clock *core.FakeClock, s core.Store) {
	// Only a failing test waits this long.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	events := fake.NewEvents()
	coordinator := rpc.NewServer(s, events, clock, rpc.Config{LeaseTTL: ttl, RetryAfter: time.Millisecond})
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	pb.RegisterCoordinatorServiceServer(server, coordinator)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := pb.NewCoordinatorServiceClient(conn)

	run, err := s.CreateRun(ctx, core.RunSpec{
		Binary: core.Binary{Path: "sample.test", Hash: "hash-1"},
		Shards: [][]core.Test{{{Name: "TestA"}, {Name: "TestB"}, {Name: "TestC"}}},
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	start := func(w *worker.Worker) {
		workerCtx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			w.Run(workerCtx)
		}()
		t.Cleanup(func() {
			stop()
			<-done
		})
	}

	// The first worker finishes TestA, then stalls in TestB.
	runner := hangsOn{name: "TestB", started: make(chan struct{}), release: make(chan struct{})}
	receipts := make(chan pb.Receipt, 3)
	start(&worker.Worker{
		ID: "dead", Client: cutOff{client, receipts}, Runner: runner, Clock: clock, RetryDelay: time.Millisecond,
	})
	select {
	case <-runner.started:
	case <-ctx.Done():
		t.Fatal("the first worker did not reach TestB")
	}
	if got := <-receipts; got != pb.Receipt_RECEIPT_RECORDED {
		t.Fatalf("receipt for TestA = %s", got)
	}

	clock.Advance(ttl)
	if err := coordinator.ExpireLeases(ctx); err != nil {
		t.Fatalf("ExpireLeases: %v", err)
	}
	start(&worker.Worker{
		ID: "alive", Client: client, Runner: fake.Runner{
			BinaryPath: "sample.test",
			Outcomes:   map[string]core.Outcome{"TestB": core.OutcomePassed, "TestC": core.OutcomePassed},
		}, Clock: core.SystemClock{}, RetryDelay: time.Millisecond,
	})

	ch, err := events.Subscribe(ctx, run.ID, 0)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	var changes []string
	for passed := 0; passed < 3; {
		event, ok := <-ch
		if !ok {
			t.Fatalf("the run did not finish; events so far: %v", changes)
		}
		changes = append(changes, string(event.State)+" "+string(event.Worker))
		if event.State == core.StatePassed {
			passed++
		}
	}
	want := []string{
		"LEASED dead", "LEASED dead", "LEASED dead", "PASSED dead",
		"QUEUED dead", "QUEUED dead",
		"LEASED alive", "LEASED alive", "PASSED alive", "PASSED alive",
	}
	if !slices.Equal(changes, want) {
		t.Errorf("events = %v, want %v", changes, want)
	}

	// The first worker comes back with its result for TestB.
	close(runner.release)
	select {
	case got := <-receipts:
		if got != pb.Receipt_RECEIPT_STALE {
			t.Errorf("receipt for the late result = %s, want STALE", got)
		}
	case <-ctx.Done():
		t.Fatal("the late result was never reported")
	}

	tests, err := s.Tests(ctx, run.ID)
	if err != nil {
		t.Fatalf("Tests: %v", err)
	}
	for i, by := range []core.WorkerID{"dead", "alive", "alive"} {
		executions, err := s.Executions(ctx, tests[i].ID)
		if err != nil || len(executions) != 1 || executions[0].Worker != by || tests[i].State != core.StatePassed {
			t.Errorf("%s = %s with executions %+v, %v, want one by %s", tests[i].Name, tests[i].State, executions, err, by)
		}
	}
}
