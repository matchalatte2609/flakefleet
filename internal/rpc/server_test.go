package rpc_test

import (
	"context"
	"errors"
	"net"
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
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

// start serves a Server over an in-process connection.
func start(t *testing.T, store core.Store, events core.Events) pb.CoordinatorServiceClient {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	pb.RegisterCoordinatorServiceServer(server, rpc.NewServer(store, events, core.SystemClock{},
		rpc.Config{LeaseTTL: 15 * time.Second, RetryAfter: time.Second}))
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
	return pb.NewCoordinatorServiceClient(conn)
}

func TestClaimHeartbeatReport(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store := fake.NewStore(core.SystemClock{}, core.DetectorFunc(
		func(current, _ []core.Outcome, budget int) core.TestState { return core.Decide(current, budget) }))
	events := fake.NewEvents()
	client := start(t, store, events)

	idle, err := client.Claim(ctx, &pb.ClaimRequest{WorkerId: "w1"})
	if err != nil || idle.GetShard() != nil || idle.GetRetryAfter().AsDuration() != time.Second {
		t.Fatalf("Claim with no work = %v, %v", idle, err)
	}

	run, err := store.CreateRun(ctx, core.RunSpec{
		Binary: core.Binary{Path: "sample.test", Hash: "hash-1"},
		Shards: [][]core.Test{{{Name: "TestA", Timeout: 2 * time.Second, Env: map[string]string{"K": "v"}}}},
		// Passed through to the worker as it is.
		TraceParent: "parent-1",
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	claimed, err := client.Claim(ctx, &pb.ClaimRequest{WorkerId: "w1"})
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	shard := claimed.GetShard()
	if shard.GetBinaryPath() != "sample.test" || shard.GetBinaryHash() != "hash-1" || shard.GetTraceParent() != "parent-1" ||
		shard.GetLeaseDuration().AsDuration() != 15*time.Second || len(shard.GetTests()) != 1 {
		t.Fatalf("shard = %v", shard)
	}
	test := shard.GetTests()[0]
	if test.GetName() != "TestA" || test.GetTimeout().AsDuration() != 2*time.Second || test.GetEnv()["K"] != "v" {
		t.Fatalf("test = %v", test)
	}

	beat := &pb.HeartbeatRequest{WorkerId: "w1", Lease: shard.GetLease()}
	if got, err := client.Heartbeat(ctx, beat); err != nil || !got.GetLeaseHeld() {
		t.Fatalf("Heartbeat = %v, %v", got, err)
	}

	report := &pb.ReportRequest{WorkerId: "w1", Lease: shard.GetLease(), Results: []*pb.Result{
		{TestId: test.GetTestId(), Outcome: pb.Outcome_OUTCOME_PASSED},
	}}
	for _, want := range []pb.Receipt{pb.Receipt_RECEIPT_RECORDED, pb.Receipt_RECEIPT_DUPLICATE} {
		got, err := client.Report(ctx, report)
		if err != nil || len(got.GetReceipts()) != 1 || got.GetReceipts()[0] != want {
			t.Fatalf("Report = %v, %v, want %s", got, err, want)
		}
	}
	if got, err := client.Heartbeat(ctx, beat); err != nil || got.GetLeaseHeld() {
		t.Errorf("Heartbeat after the shard finished = %v, %v", got, err)
	}

	// One event for the claim and one for the pass. The duplicate adds none.
	ch, err := events.Subscribe(ctx, run.ID, 0)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	for _, want := range []core.TestState{core.StateLeased, core.StatePassed} {
		if got := <-ch; got.State != want || got.Worker != "w1" {
			t.Errorf("event = %+v, want %s from w1", got, want)
		}
	}
	events.Publish(ctx, core.Event{RunID: run.ID, TestID: "end"})
	if got := <-ch; got.TestID != "end" {
		t.Errorf("unexpected extra event %+v", got)
	}
}

func TestBadRequests(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := start(t, fake.NewStore(core.SystemClock{}, nil), fake.NewEvents())
	lease := &pb.Lease{ShardId: "999999", Attempt: 1}

	_, noWorker := client.Claim(ctx, &pb.ClaimRequest{})
	_, noLease := client.Heartbeat(ctx, &pb.HeartbeatRequest{WorkerId: "w1"})
	_, noOutcome := client.Report(ctx, &pb.ReportRequest{WorkerId: "w1", Lease: lease, Results: []*pb.Result{{TestId: "1"}}})
	_, noShard := client.Report(ctx, &pb.ReportRequest{WorkerId: "w1", Lease: lease})

	for name, c := range map[string]struct {
		err  error
		want codes.Code
	}{
		"claim without worker":    {noWorker, codes.InvalidArgument},
		"heartbeat without lease": {noLease, codes.InvalidArgument},
		"result without outcome":  {noOutcome, codes.InvalidArgument},
		"unknown shard":           {noShard, codes.NotFound},
	} {
		if got := status.Code(c.err); got != c.want {
			t.Errorf("%s: code %s, want %s", name, got, c.want)
		}
	}
}

// slowRecord holds Record back after it has stored the results, as a report that
// is slow to publish would, and says when a claim has found a shard.
type slowRecord struct {
	core.Store
	recorded, claimed, release chan struct{}
}

func (s slowRecord) Claim(ctx context.Context, worker core.WorkerID, ttl time.Duration) (core.Shard, core.Lease, error) {
	shard, lease, err := s.Store.Claim(ctx, worker, ttl)
	if err == nil {
		s.claimed <- struct{}{}
	}
	return shard, lease, err
}

func (s slowRecord) Record(ctx context.Context, lease core.Lease, results []core.Result) ([]core.Recorded, error) {
	recorded, err := s.Store.Record(ctx, lease, results)
	s.recorded <- struct{}{}
	<-s.release
	return recorded, err
}

// A requeued test that is claimed at once must not show QUEUED after LEASED.
func TestRequeueIsPublishedBeforeTheNextClaim(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store := slowRecord{
		Store: fake.NewStore(core.SystemClock{}, core.DetectorFunc(
			func(current, _ []core.Outcome, budget int) core.TestState { return core.Decide(current, budget) })),
		recorded: make(chan struct{}, 1), claimed: make(chan struct{}, 2), release: make(chan struct{}),
	}
	events := fake.NewEvents()
	client := start(t, store, events)

	run, err := store.CreateRun(ctx, core.RunSpec{
		Binary:      core.Binary{Path: "sample.test", Hash: "hash-1"},
		Shards:      [][]core.Test{{{Name: "TestA"}}},
		RerunBudget: 1,
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	first, err := client.Claim(ctx, &pb.ClaimRequest{WorkerId: "w1"})
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	<-store.claimed

	reported := make(chan error, 1)
	go func() {
		_, err := client.Report(ctx, &pb.ReportRequest{WorkerId: "w1", Lease: first.GetShard().GetLease(),
			Results: []*pb.Result{{TestId: first.GetShard().GetTests()[0].GetTestId(), Outcome: pb.Outcome_OUTCOME_FAILED}}})
		reported <- err
	}()
	<-store.recorded

	claimed := make(chan error, 1)
	go func() {
		_, err := client.Claim(ctx, &pb.ClaimRequest{WorkerId: "w2"})
		claimed <- err
	}()
	<-store.claimed
	// Gives a claim that does not wait the time to publish too early.
	select {
	case err := <-claimed:
		t.Errorf("the claim finished before the report had published: %v", err)
		claimed <- err
	case <-time.After(100 * time.Millisecond):
	}
	close(store.release)
	for _, done := range []chan error{reported, claimed} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}

	ch, err := events.Subscribe(ctx, run.ID, 0)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	for _, want := range []core.TestState{core.StateLeased, core.StateQueued, core.StateLeased} {
		if got := <-ch; got.State != want {
			t.Errorf("event = %+v, want %s", got, want)
		}
	}
}

// slowExpire holds ExpireLeases back after it has requeued the tests.
type slowExpire struct {
	slowRecord
	err error
}

func (s slowExpire) Record(ctx context.Context, lease core.Lease, results []core.Result) ([]core.Recorded, error) {
	return s.Store.Record(ctx, lease, results)
}

func (s slowExpire) ExpireLeases(ctx context.Context) ([]core.TestStatus, error) {
	if s.err != nil {
		return nil, s.err
	}
	tests, err := s.Store.ExpireLeases(ctx)
	s.recorded <- struct{}{}
	<-s.release
	return tests, err
}

// The tests that an expiry requeues must show QUEUED before the LEASED of the
// claim that takes them next.
func TestExpiryIsPublishedBeforeTheNextClaim(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	clock := core.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	store := slowExpire{slowRecord: slowRecord{
		Store:    fake.NewStore(clock, nil),
		recorded: make(chan struct{}, 1), claimed: make(chan struct{}, 2), release: make(chan struct{}),
	}}
	events := fake.NewEvents()
	server := rpc.NewServer(store, events, clock, rpc.Config{LeaseTTL: 15 * time.Second})

	run, err := store.CreateRun(ctx, core.RunSpec{
		Binary: core.Binary{Path: "sample.test", Hash: "hash-1"},
		Shards: [][]core.Test{{{Name: "TestA"}}},
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if _, err := server.Claim(ctx, &pb.ClaimRequest{WorkerId: "w1"}); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	<-store.claimed
	clock.Advance(15 * time.Second)

	expired := make(chan error, 1)
	go func() { expired <- server.ExpireLeases(ctx) }()
	<-store.recorded

	claimed := make(chan error, 1)
	go func() {
		_, err := server.Claim(ctx, &pb.ClaimRequest{WorkerId: "w2"})
		claimed <- err
	}()
	<-store.claimed
	// Gives a claim that does not wait the time to publish too early.
	select {
	case err := <-claimed:
		t.Errorf("the claim finished before the expiry had published: %v", err)
		claimed <- err
	case <-time.After(100 * time.Millisecond):
	}
	close(store.release)
	for _, done := range []chan error{expired, claimed} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}

	ch, err := events.Subscribe(ctx, run.ID, 0)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	for _, want := range []core.Event{
		{State: core.StateLeased, Worker: "w1"},
		{State: core.StateQueued, Worker: "w1"},
		{State: core.StateLeased, Worker: "w2"},
	} {
		got := <-ch
		if got.State != want.State || got.Worker != want.Worker || got.RunID != run.ID || got.TestID == "" {
			t.Errorf("event = %+v, want %s from %s", got, want.State, want.Worker)
		}
	}
}

func TestExpireLeasesReturnsTheQueuesError(t *testing.T) {
	broken := errors.New("broken")
	server := rpc.NewServer(slowExpire{err: broken}, fake.NewEvents(), core.SystemClock{}, rpc.Config{})
	if err := server.ExpireLeases(context.Background()); !errors.Is(err, broken) {
		t.Errorf("ExpireLeases = %v, want %v", err, broken)
	}
}
