package rpc_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/rpc"
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

func abortSpec() core.RunSpec {
	return core.RunSpec{
		Binary: core.Binary{Path: "sample.test", Hash: "hash-1"},
		Shards: [][]core.Test{{{Name: "TestA"}}},
	}
}

func wantEvents(ctx context.Context, t *testing.T, events core.Events, id core.RunID, want ...core.TestState) {
	t.Helper()
	// Marks the end, so that an extra event is seen.
	events.Publish(ctx, core.Event{RunID: id, TestID: "end"})
	ch, err := events.Subscribe(ctx, id, 0)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	for _, state := range want {
		if got := <-ch; got.State != state || got.TestID == "end" {
			t.Errorf("event = %+v, want %s", got, state)
		}
	}
	if got := <-ch; got.TestID != "end" {
		t.Errorf("unexpected extra event %+v", got)
	}
}

func TestAbortPublishes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	clock := core.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	store := fake.NewStore(clock, nil)
	events := fake.NewEvents()
	server := rpc.NewServer(store, events, clock, rpc.Config{LeaseTTL: 15 * time.Second})

	run, err := store.CreateRun(ctx, abortSpec())
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	claimed, err := server.Claim(ctx, &pb.ClaimRequest{WorkerId: "w1"})
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	aborted, err := server.Abort(ctx, run.ID)
	if err != nil || len(aborted) != 1 || aborted[0].State != core.StateTimedOut {
		t.Fatalf("Abort = %+v, %v", aborted, err)
	}
	beat, err := server.Heartbeat(ctx, &pb.HeartbeatRequest{WorkerId: "w1", Lease: claimed.GetShard().GetLease()})
	if err != nil || beat.GetLeaseHeld() {
		t.Errorf("Heartbeat after abort = %v, %v", beat, err)
	}
	wantEvents(ctx, t, events, run.ID, core.StateLeased, core.StateTimedOut)

	if _, err := server.Abort(ctx, "999999"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Abort of an unknown run = %v, want ErrNotFound", err)
	}
}

// slowClaim holds Claim back after it has leased the shard.
type slowClaim struct {
	*fake.Store
	claimed, release chan struct{}
}

func (s slowClaim) Claim(ctx context.Context, worker core.WorkerID, ttl time.Duration) (core.Shard, core.Lease, error) {
	shard, lease, err := s.Store.Claim(ctx, worker, ttl)
	s.claimed <- struct{}{}
	<-s.release
	return shard, lease, err
}

// An abort that arrives during a claim must show TIMED_OUT after LEASED.
func TestAbortIsPublishedAfterTheClaim(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store := slowClaim{
		Store:   fake.NewStore(core.SystemClock{}, nil),
		claimed: make(chan struct{}, 1), release: make(chan struct{}),
	}
	events := fake.NewEvents()
	server := rpc.NewServer(store, events, core.SystemClock{}, rpc.Config{LeaseTTL: 15 * time.Second})
	run, err := store.CreateRun(ctx, abortSpec())
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	claimed := make(chan error, 1)
	go func() {
		_, err := server.Claim(ctx, &pb.ClaimRequest{WorkerId: "w1"})
		claimed <- err
	}()
	<-store.claimed
	aborted := make(chan error, 1)
	go func() {
		_, err := server.Abort(ctx, run.ID)
		aborted <- err
	}()
	// Gives an abort that does not wait the time to publish too early.
	select {
	case err := <-aborted:
		t.Errorf("the abort finished before the claim had published: %v", err)
		aborted <- err
	case <-time.After(100 * time.Millisecond):
	}
	close(store.release)
	for _, done := range []chan error{claimed, aborted} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	wantEvents(ctx, t, events, run.ID, core.StateLeased, core.StateTimedOut)
}

func TestAbortNeedsAnAborter(t *testing.T) {
	// Embedding the interface hides the fake's Abort.
	queue := struct{ core.Store }{fake.NewStore(core.SystemClock{}, nil)}
	server := rpc.NewServer(queue, fake.NewEvents(), core.SystemClock{}, rpc.Config{})
	if _, err := server.Abort(context.Background(), "1"); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Abort = %v, want ErrUnsupported", err)
	}
}
