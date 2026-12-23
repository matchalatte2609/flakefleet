package worker_test

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/worker"
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

// oneShard hands out a single shard, then stops the worker at its next claim.
type oneShard struct {
	pb.CoordinatorServiceClient
	tests   int
	receipt pb.Receipt
	stop    context.CancelFunc
	// lease and traceParent go out with the shard.
	lease       time.Duration
	traceParent string
	// held is the answer to heartbeats, and beats receives each one.
	held  bool
	beats chan *pb.HeartbeatRequest

	claimed  bool
	mu       sync.Mutex
	reported []string
}

func (c *oneShard) Claim(context.Context, *pb.ClaimRequest, ...grpc.CallOption) (*pb.ClaimResponse, error) {
	if c.claimed {
		c.stop()
		return &pb.ClaimResponse{}, nil
	}
	c.claimed = true
	shard := &pb.Shard{Lease: &pb.Lease{ShardId: "s1", Attempt: 1}, TraceParent: c.traceParent}
	if c.lease > 0 {
		shard.LeaseDuration = durationpb.New(c.lease)
	}
	for i := range c.tests {
		shard.Tests = append(shard.Tests, &pb.Test{TestId: strconv.Itoa(i), Name: strconv.Itoa(i)})
	}
	return &pb.ClaimResponse{Shard: shard}, nil
}

func (c *oneShard) Report(_ context.Context, req *pb.ReportRequest, _ ...grpc.CallOption) (*pb.ReportResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reported = append(c.reported, req.GetResults()[0].GetTestId())
	return &pb.ReportResponse{Receipts: []pb.Receipt{c.receipt}}, nil
}

func (c *oneShard) Heartbeat(_ context.Context, req *pb.HeartbeatRequest, _ ...grpc.CallOption) (*pb.HeartbeatResponse, error) {
	c.beats <- req
	return &pb.HeartbeatResponse{LeaseHeld: c.held}, nil
}

// tickClock fires a wait only when the test sends a tick, and says how long
// each wait was asked to be.
type tickClock struct {
	core.Clock
	asked chan time.Duration
	ticks chan time.Time
}

func (c tickClock) After(d time.Duration) <-chan time.Time {
	if d > 0 {
		c.asked <- d
	}
	return c.ticks
}

type runnerFunc func(context.Context, core.Test) error

func (f runnerFunc) Run(ctx context.Context, _ core.Binary, test core.Test) (core.Result, error) {
	if err := f(ctx, test); err != nil {
		return core.Result{}, err
	}
	return core.Result{TestID: test.ID, Outcome: core.OutcomePassed}, nil
}

// runShard runs one shard to the end and returns the tests reported, in order.
func runShard(t *testing.T, parallel, tests int, receipt pb.Receipt, run runnerFunc) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := &oneShard{tests: tests, receipt: receipt, stop: cancel}
	w := &worker.Worker{ID: "w1", Client: client, Runner: run, Clock: core.SystemClock{}, Parallel: parallel}
	w.Run(ctx)
	if ctx.Err() != context.Canceled {
		t.Fatal("the shard did not finish in time")
	}
	return client.reported
}

// gauge counts the tests running at once.
type gauge struct {
	mu        sync.Mutex
	now, most int
}

func (g *gauge) add(n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now += n
	g.most = max(g.most, g.now)
}

func TestWorkerPool(t *testing.T) {
	const recorded = pb.Receipt_RECEIPT_RECORDED

	for _, size := range []int{0, 1} {
		t.Run("size "+strconv.Itoa(size)+" is serial and ordered", func(t *testing.T) {
			var running gauge
			got := runShard(t, size, 5, recorded, func(context.Context, core.Test) error {
				running.add(1)
				defer running.add(-1)
				time.Sleep(time.Millisecond)
				return nil
			})
			if want := []string{"0", "1", "2", "3", "4"}; running.most != 1 || !slices.Equal(got, want) {
				t.Errorf("%d at once, reported %v", running.most, got)
			}
		})
	}

	t.Run("runs as many at once as its size", func(t *testing.T) {
		var running gauge
		var started sync.WaitGroup
		started.Add(3)
		all := make(chan struct{})
		go func() { started.Wait(); close(all) }()
		got := runShard(t, 3, 9, recorded, func(ctx context.Context, test core.Test) error {
			running.add(1)
			defer running.add(-1)
			// The first three wait for each other, which needs three at once.
			if n, _ := strconv.Atoi(string(test.ID)); n < 3 {
				started.Done()
				select {
				case <-all:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		})
		slices.Sort(got)
		if running.most != 3 || len(slices.Compact(got)) != 9 {
			t.Errorf("%d at once, reported %v", running.most, got)
		}
	})

	t.Run("a stale lease stops the running tests", func(t *testing.T) {
		blocked := make(chan struct{})
		var ran gauge
		got := runShard(t, 2, 6, pb.Receipt_RECEIPT_STALE, func(ctx context.Context, test core.Test) error {
			ran.add(1)
			if test.ID == "0" {
				<-blocked
				return nil
			}
			close(blocked)
			<-ctx.Done()
			return ctx.Err()
		})
		if !slices.Equal(got, []string{"0"}) || ran.now != 2 {
			t.Errorf("started %d tests, reported %v", ran.now, got)
		}
	})
}

// beating starts a worker on one test with a 30s lease, and returns what drives it.
func beating(t *testing.T, held bool, run runnerFunc) (*oneShard, tickClock, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	client := &oneShard{
		tests: 1, receipt: pb.Receipt_RECEIPT_RECORDED, stop: cancel,
		lease: 30 * time.Second, held: held, beats: make(chan *pb.HeartbeatRequest, 8),
	}
	clock := tickClock{Clock: core.SystemClock{}, asked: make(chan time.Duration, 8), ticks: make(chan time.Time)}
	w := &worker.Worker{ID: "w1", Client: client, Runner: run, Clock: clock}
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()
	return client, clock, done
}

func TestHeartbeats(t *testing.T) {
	t.Run("keep coming while a test runs", func(t *testing.T) {
		release := make(chan struct{})
		client, clock, done := beating(t, true, func(context.Context, core.Test) error {
			<-release
			return nil
		})
		for range 2 {
			if every := <-clock.asked; every != 10*time.Second {
				t.Errorf("waited %v between heartbeats", every)
			}
			clock.ticks <- time.Time{}
			if beat := <-client.beats; beat.GetWorkerId() != "w1" || beat.GetLease().GetAttempt() != 1 {
				t.Errorf("heartbeat = %v", beat)
			}
		}
		close(release)
		<-done
		if !slices.Equal(client.reported, []string{"0"}) {
			t.Errorf("reported %v", client.reported)
		}
	})

	t.Run("a lost lease stops the running test", func(t *testing.T) {
		client, clock, done := beating(t, false, func(ctx context.Context, _ core.Test) error {
			<-ctx.Done()
			return ctx.Err()
		})
		clock.ticks <- time.Time{}
		<-done
		if len(client.reported) != 0 {
			t.Errorf("reported %v", client.reported)
		}
	})
}

func TestShardCarriesTheRunsTrace(t *testing.T) {
	const id = "0af7651916cd43dd8448eb211c80319c"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var got string
	w := &worker.Worker{
		ID:     "w1",
		Client: &oneShard{tests: 1, stop: cancel, traceParent: "00-" + id + "-b7ad6b7169203331-01"},
		Runner: runnerFunc(func(ctx context.Context, _ core.Test) error {
			got = trace.SpanContextFromContext(ctx).TraceID().String()
			return nil
		}),
		Clock: core.SystemClock{},
	}
	w.Run(ctx)
	if got != id {
		t.Errorf("the test ran in trace %s", got)
	}
}
