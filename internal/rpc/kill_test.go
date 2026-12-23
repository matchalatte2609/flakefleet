package rpc_test

import (
	"context"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/rpc"
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

func TestKillOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	clock := core.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	store := fake.NewStore(clock, nil)
	server := rpc.NewServer(store, fake.NewEvents(), clock, rpc.Config{LeaseTTL: 15 * time.Second})
	spec := abortSpec()
	spec.Shards = [][]core.Test{{{Name: "TestA"}}, {{Name: "TestB"}}}
	if _, err := store.CreateRun(ctx, spec); err != nil {
		t.Fatal(err)
	}
	claim := func() *pb.Lease {
		t.Helper()
		resp, err := server.Claim(ctx, &pb.ClaimRequest{WorkerId: "w1"})
		if err != nil || resp.GetShard() == nil {
			t.Fatalf("Claim = %v, %v", resp, err)
		}
		return resp.GetShard().GetLease()
	}
	die := func(lease *pb.Lease) bool {
		t.Helper()
		resp, err := server.Heartbeat(ctx, &pb.HeartbeatRequest{WorkerId: "w1", Lease: lease})
		if err != nil || !resp.GetLeaseHeld() {
			t.Fatalf("Heartbeat = %v, %v", resp, err)
		}
		return resp.GetDie()
	}

	lease := claim()
	if die(lease) {
		t.Error("told to die without an order")
	}
	server.Kill("w1")
	if !die(lease) || die(lease) {
		t.Error("an order must be given exactly once")
	}

	server.Kill("w1")
	clock.Advance(15 * time.Second)
	lease = claim()
	if die(lease) {
		t.Error("an order outlived the shard it was meant for")
	}
}
