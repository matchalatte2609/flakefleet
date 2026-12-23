package rpc

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/matchalatte2609/flakefleet/internal/core"
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

// Config sets the timing the server hands to workers.
type Config struct {
	// LeaseTTL is how long a claim or heartbeat holds a shard.
	LeaseTTL time.Duration
	// RetryAfter is how long an idle worker waits before claiming again.
	RetryAfter time.Duration
}

// Server answers workers' calls from a core.Queue and publishes the state
// changes they cause.
type Server struct {
	pb.UnimplementedCoordinatorServiceServer

	queue  core.Queue
	events core.Events
	clock  core.Clock
	config Config

	// order keeps the events of a test in the order its changes happened. A
	// report can requeue a test that another worker claims at once, so a report
	// holds the read side from before it records until it has published, as
	// ExpireLeases does, and a claim takes the write side to publish.
	order sync.RWMutex
	// claims keeps an abort from landing between a claim and the publishing of
	// its events, which would leave a view showing an aborted test as LEASED. A
	// claim holds the read side for both, and Abort the write side.
	claims sync.RWMutex

	mu sync.Mutex
	// doomed holds, for each worker that is to die, until when the order stands.
	doomed map[core.WorkerID]time.Time
}

var _ core.Aborter = (*Server)(nil)

// NewServer returns a Server.
func NewServer(queue core.Queue, events core.Events, clock core.Clock, config Config) *Server {
	return &Server{queue: queue, events: events, clock: clock, config: config}
}

// Kill tells a worker to die, in the answer to its next heartbeat or report. It
// is for a worker that holds a shard. The order lapses if the worker claims
// another shard first, or says nothing for a whole lease, so that it cannot hit
// later work.
func (s *Server) Kill(worker core.WorkerID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.doomed == nil {
		s.doomed = map[core.WorkerID]time.Time{}
	}
	s.doomed[worker] = s.clock.Now().Add(s.config.LeaseTTL)
}

// takeOrder reports whether the worker is to die, and forgets the order.
func (s *Server) takeOrder(worker core.WorkerID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	until, ok := s.doomed[worker]
	delete(s.doomed, worker)
	return ok && s.clock.Now().Before(until)
}

// Claim implements the Claim call.
func (s *Server) Claim(ctx context.Context, req *pb.ClaimRequest) (*pb.ClaimResponse, error) {
	worker := core.WorkerID(req.GetWorkerId())
	if worker == "" {
		return nil, status.Error(codes.InvalidArgument, "worker_id is required")
	}
	// Whatever it was to be killed in the middle of is over.
	s.takeOrder(worker)
	s.claims.RLock()
	defer s.claims.RUnlock()
	shard, lease, err := s.queue.Claim(ctx, worker, s.config.LeaseTTL)
	if errors.Is(err, core.ErrNoWork) {
		return &pb.ClaimResponse{RetryAfter: durationpb.New(s.config.RetryAfter)}, nil
	}
	if err != nil {
		return nil, toStatus(err)
	}

	out := &pb.Shard{
		Lease:         &pb.Lease{ShardId: string(lease.ShardID), Attempt: lease.Attempt},
		LeaseDuration: durationpb.New(s.config.LeaseTTL),
		BinaryPath:    shard.Binary.Path,
		BinaryHash:    shard.Binary.Hash,
		TraceParent:   shard.TraceParent,
	}
	events := make([]core.Event, len(shard.Tests))
	for i, t := range shard.Tests {
		out.Tests = append(out.Tests, &pb.Test{
			TestId:  string(t.ID),
			Name:    t.Name,
			Timeout: durationpb.New(t.Timeout),
			Env:     t.Env,
		})
		events[i] = core.Event{RunID: shard.RunID, TestID: t.ID, State: core.StateLeased, Worker: worker, At: s.clock.Now()}
	}
	// Waits for the reports that may have requeued these tests to publish.
	s.order.Lock()
	s.events.Publish(ctx, events...)
	s.order.Unlock()
	return &pb.ClaimResponse{Shard: out}, nil
}

// Heartbeat implements the Heartbeat call.
func (s *Server) Heartbeat(ctx context.Context, req *pb.HeartbeatRequest) (*pb.HeartbeatResponse, error) {
	lease, err := toLease(req.GetWorkerId(), req.GetLease())
	if err != nil {
		return nil, err
	}
	_, err = s.queue.Heartbeat(ctx, lease, s.config.LeaseTTL)
	if errors.Is(err, core.ErrLeaseLost) {
		return &pb.HeartbeatResponse{LeaseHeld: false}, nil
	}
	if err != nil {
		return nil, toStatus(err)
	}
	return &pb.HeartbeatResponse{LeaseHeld: true, Die: s.takeOrder(lease.Worker)}, nil
}

// Report implements the Report call.
func (s *Server) Report(ctx context.Context, req *pb.ReportRequest) (*pb.ReportResponse, error) {
	lease, err := toLease(req.GetWorkerId(), req.GetLease())
	if err != nil {
		return nil, err
	}
	results := make([]core.Result, len(req.GetResults()))
	for i, r := range req.GetResults() {
		outcome, ok := outcomes[r.GetOutcome()]
		if !ok {
			return nil, status.Errorf(codes.InvalidArgument, "result %d has no known outcome", i)
		}
		results[i] = core.Result{
			TestID:   core.TestID(r.GetTestId()),
			Outcome:  outcome,
			Duration: r.GetDuration().AsDuration(),
			Output:   r.GetOutput(),
		}
	}

	s.order.RLock()
	defer s.order.RUnlock()
	recorded, err := s.queue.Record(ctx, lease, results)
	if err != nil {
		return nil, toStatus(err)
	}
	resp := &pb.ReportResponse{}
	var events []core.Event
	for i, r := range recorded {
		resp.Receipts = append(resp.Receipts, receipts[r.Receipt])
		if r.Receipt == core.ReceiptRecorded {
			events = append(events, core.Event{
				RunID: r.RunID, TestID: results[i].TestID, State: r.State, Worker: lease.Worker, At: s.clock.Now(),
			})
		}
	}
	s.events.Publish(ctx, events...)
	resp.Die = s.takeOrder(lease.Worker)
	return resp, nil
}

// ExpireLeases takes back the leases that have run out and publishes what that
// did to their tests. The coordinator calls it from a timer.
func (s *Server) ExpireLeases(ctx context.Context) error {
	s.order.RLock()
	defer s.order.RUnlock()
	tests, err := s.queue.ExpireLeases(ctx)
	if err != nil {
		return fmt.Errorf("expire leases: %w", err)
	}
	events := make([]core.Event, len(tests))
	for i, t := range tests {
		events[i] = core.Event{RunID: t.RunID, TestID: t.ID, State: t.State, Worker: t.Worker, At: s.clock.Now()}
	}
	s.events.Publish(ctx, events...)
	return nil
}

// Abort implements core.Aborter on the server's queue and publishes what it did,
// so whatever ends a run early must call this rather than the queue. It returns
// an error wrapping errors.ErrUnsupported if the queue is not a core.Aborter.
func (s *Server) Abort(ctx context.Context, id core.RunID) ([]core.TestStatus, error) {
	aborter, ok := s.queue.(core.Aborter)
	if !ok {
		return nil, fmt.Errorf("abort run %q: the queue cannot abort: %w", id, errors.ErrUnsupported)
	}
	// Alone: a report that requeued a test must not publish that after this has
	// published the test as TIMED_OUT.
	s.claims.Lock()
	defer s.claims.Unlock()
	s.order.Lock()
	defer s.order.Unlock()
	tests, err := aborter.Abort(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("abort: %w", err)
	}
	events := make([]core.Event, len(tests))
	for i, t := range tests {
		events[i] = core.Event{RunID: t.RunID, TestID: t.ID, State: t.State, Worker: t.Worker, At: s.clock.Now()}
	}
	s.events.Publish(ctx, events...)
	return tests, nil
}

var outcomes = map[pb.Outcome]core.Outcome{
	pb.Outcome_OUTCOME_PASSED:    core.OutcomePassed,
	pb.Outcome_OUTCOME_FAILED:    core.OutcomeFailed,
	pb.Outcome_OUTCOME_TIMED_OUT: core.OutcomeTimedOut,
}

var receipts = map[core.Receipt]pb.Receipt{
	core.ReceiptRecorded:  pb.Receipt_RECEIPT_RECORDED,
	core.ReceiptDuplicate: pb.Receipt_RECEIPT_DUPLICATE,
	core.ReceiptStale:     pb.Receipt_RECEIPT_STALE,
}

func toLease(worker string, lease *pb.Lease) (core.Lease, error) {
	if worker == "" || lease.GetShardId() == "" {
		return core.Lease{}, status.Error(codes.InvalidArgument, "worker_id and lease are required")
	}
	return core.Lease{
		ShardID: core.ShardID(lease.GetShardId()),
		Attempt: lease.GetAttempt(),
		Worker:  core.WorkerID(worker),
	}, nil
}

func toStatus(err error) error {
	if errors.Is(err, core.ErrNotFound) {
		return status.Error(codes.NotFound, err.Error())
	}
	return status.Error(codes.Internal, err.Error())
}
