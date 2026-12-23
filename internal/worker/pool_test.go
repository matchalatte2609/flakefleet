package worker_test

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"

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
	shard := &pb.Shard{Lease: &pb.Lease{ShardId: "s1", Attempt: 1}}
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
