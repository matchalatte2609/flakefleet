package core

import (
	"context"
	"errors"
	"time"
)

// Errors that implementations return, possibly wrapped. Test with errors.Is.
var (
	// ErrNoWork means nothing is queued.
	ErrNoWork = errors.New("no work queued")
	// ErrLeaseLost means the lease is no longer held.
	ErrLeaseLost = errors.New("lease lost")
	// ErrNotFound means the run or test does not exist.
	ErrNotFound = errors.New("not found")
)

// MaxExpiries is how many expired leases a shard is given before it is given up.
const MaxExpiries = 10

// RunSpec describes a run to create.
type RunSpec struct {
	Binary Binary
	// Shards holds the tests already split into batches, in the order the
	// batches should be claimed. Test IDs are left empty; the store assigns them.
	Shards      [][]Test
	RerunBudget int
	// TraceParent is the W3C traceparent of the request that created the run,
	// so that a trace can follow it to the workers. Empty means no trace.
	TraceParent string
	// UseCache creates a test whose CacheKey already has a clean pass as
	// PASSED and Cached, so that no worker runs it. A clean pass is a test that
	// ended PASSED without failing once in its run. They are remembered whether
	// or not the run that made them used the cache.
	UseCache bool
}

// Sharder splits the tests of a suite into the batches of a run, in the order
// the batches should be claimed. durations holds what Runs.Durations knows.
type Sharder func(tests []Test, durations map[string]time.Duration) [][]Test

// Run is one execution of a suite.
type Run struct {
	ID          RunID
	BinaryHash  string
	RerunBudget int
	Created     time.Time
}

// TestStatus is where one test of a run stands.
type TestStatus struct {
	ID    TestID
	RunID RunID
	Name  string
	State TestState
	// Worker holds or last held the test. It is empty before the first claim.
	Worker WorkerID
	// Cached means the pass was taken from the cache, so the test has no worker
	// and no executions in this run.
	Cached bool
}

// Execution is one recorded execution of a test.
type Execution struct {
	Result
	Worker     WorkerID
	Attempt    int64
	RecordedAt time.Time
}

// Receipt says what happened to one reported result.
type Receipt string

// The receipts.
const (
	ReceiptRecorded  Receipt = "RECORDED"
	ReceiptDuplicate Receipt = "DUPLICATE"
	ReceiptStale     Receipt = "STALE"
)

// Recorded is the answer to one reported result.
type Recorded struct {
	Receipt Receipt
	// RunID is the run that the test belongs to.
	RunID RunID
	// State is the state of the test after the call.
	State TestState
}

// Detector decides the state of a test after an execution. current holds the
// outcomes in this run, oldest first. prior holds the outcomes of the same test
// name at the same binary hash in other runs. QUEUED means run it again.
type Detector interface {
	Decide(current, prior []Outcome, rerunBudget int) TestState
}

// DetectorFunc adapts a function to a Detector.
type DetectorFunc func(current, prior []Outcome, rerunBudget int) TestState

// Decide calls f.
func (f DetectorFunc) Decide(current, prior []Outcome, rerunBudget int) TestState {
	return f(current, prior, rerunBudget)
}

// Queue hands out shards and takes results. Implementations take a Clock and a
// Detector when built, and are safe for concurrent use.
//
// A lease is held from Claim until ExpireLeases takes it back or every test
// handed out by that claim has a result. A shard that then still has QUEUED
// tests goes back in the queue.
type Queue interface {
	// Claim leases the earliest created shard that is queued to worker for ttl
	// and raises its attempt number. The shard holds only the tests without a
	// final state, which become LEASED. It returns ErrNoWork if nothing is queued.
	Claim(ctx context.Context, worker WorkerID, ttl time.Duration) (Shard, Lease, error)

	// Heartbeat moves the expiry of a held lease to ttl from now. It returns
	// ErrLeaseLost if the lease is not held.
	Heartbeat(ctx context.Context, lease Lease, ttl time.Duration) (Lease, error)

	// Record stores results, one answer per result in the same order. A test
	// has at most one result per lease: reporting it again is DUPLICATE, even
	// after the lease has ended. Otherwise a lease that is not held is STALE.
	// Neither changes anything. A test outside the lease's shard fails the whole
	// call with ErrNotFound.
	Record(ctx context.Context, lease Lease, results []Result) ([]Recorded, error)

	// ExpireLeases takes back every lease that has expired and returns the tests
	// it moved out of LEASED, with their new state. They go back to QUEUED,
	// except that once a shard's leases have expired MaxExpiries times its tests
	// without a result become FAILED, so that a shard nothing can run ends.
	ExpireLeases(ctx context.Context) ([]TestStatus, error)
}

// Runs creates runs and reads them back.
type Runs interface {
	CreateRun(ctx context.Context, spec RunSpec) (Run, error)
	// Run returns ErrNotFound for an unknown run.
	Run(ctx context.Context, id RunID) (Run, error)
	// Tests lists the tests of a run in the order they were given.
	Tests(ctx context.Context, id RunID) ([]TestStatus, error)
	// Executions lists the recorded executions of a test, oldest first.
	Executions(ctx context.Context, id TestID) ([]Execution, error)
	// History lists every recorded outcome of a test name at a binary hash,
	// across runs, oldest first.
	History(ctx context.Context, binaryHash, testName string) ([]Outcome, error)
	// Durations gives, for each test name with a recorded execution at a binary
	// hash, how long the latest one took.
	Durations(ctx context.Context, binaryHash string) (map[string]time.Duration, error)
}

// Aborter ends a run early, for the time limit of the public demo.
type Aborter interface {
	// Abort makes every test of the run without a final state TIMED_OUT, ends
	// its leases, so that later results are STALE, and returns those tests. It
	// returns ErrNotFound for an unknown run.
	Abort(ctx context.Context, id RunID) ([]TestStatus, error)
}

// Store is all the durable state.
type Store interface {
	Queue
	Runs
}

// Runner executes one test in its own process.
type Runner interface {
	// Run returns a Result for a test that passed, failed or timed out. An
	// error means the test could not be run, so there is no outcome.
	Run(ctx context.Context, binary Binary, test Test) (Result, error)
}

// Event is one change of a test's state, for live views.
type Event struct {
	// Seq is assigned by Publish and increases within one coordinator process.
	Seq    int64
	RunID  RunID
	TestID TestID
	State  TestState
	Worker WorkerID
	At     time.Time
}

// Events carries state changes to live views. Events are not durable: an
// implementation may discard old ones, and a restart loses them all, so a view
// loads the tests from Runs each time it subscribes.
type Events interface {
	Publish(ctx context.Context, events ...Event)
	// Subscribe delivers the events of a run with Seq greater than after that are
	// still held, then new ones as they happen. The channel closes when ctx ends, or when the
	// subscriber falls too far behind and must subscribe again.
	Subscribe(ctx context.Context, id RunID, after int64) (<-chan Event, error)
}
