package store_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/coretest"
	"github.com/matchalatte2609/flakefleet/internal/store"
)

const (
	ttl      = 15 * time.Second
	claimers = 32
)

var rerunOnly = core.DetectorFunc(func(current, _ []core.Outcome, budget int) core.TestState {
	return core.Decide(current, budget)
})

// database is one empty PostgreSQL schema, dropped when the test ends.
type database struct {
	url, schema string
}

func newDatabase(t *testing.T) database {
	t.Helper()
	url := os.Getenv("FLAKEFLEET_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FLAKEFLEET_TEST_DATABASE_URL is not set")
	}
	db := database{url: url, schema: "test_store_" + strings.ToLower(rand.Text())}
	admin := db.connect(t)
	if _, err := admin.Exec(context.Background(), "CREATE SCHEMA "+db.schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	// Cleanups run last first, so this runs before admin is closed.
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+db.schema+" CASCADE"); err != nil {
			t.Errorf("drop schema: %v", err)
		}
	})
	return db
}

// connect returns a new pool on the schema, as a new process would.
func (db database) connect(t *testing.T) *pgxpool.Pool {
	t.Helper()
	config, err := pgxpool.ParseConfig(db.url)
	if err != nil {
		t.Fatalf("parse database URL: %v", err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = db.schema
	// Enough for every claimer to be inside the database at once.
	config.MaxConns = claimers + 4
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func (db database) open(t *testing.T, clock core.Clock, detector core.Detector) (*store.Store, *pgxpool.Pool) {
	t.Helper()
	pool := db.connect(t)
	if err := store.Migrate(context.Background(), pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return store.New(pool, clock, detector), pool
}

func newClock() *core.FakeClock {
	// Nanoseconds that timestamptz cannot hold.
	return core.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 123456789, time.UTC))
}

func createRun(t *testing.T, s core.Store, budget int, shards, testsPerShard int) core.Run {
	t.Helper()
	spec := core.RunSpec{Binary: core.Binary{Path: "/suites/sample.test", Hash: "hash-1"}, RerunBudget: budget}
	for range shards {
		var batch []core.Test
		for i := range testsPerShard {
			batch = append(batch, core.Test{Name: fmt.Sprintf("Test%d", i), Timeout: time.Second})
		}
		spec.Shards = append(spec.Shards, batch)
	}
	run, err := s.CreateRun(context.Background(), spec)
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	return run
}

func TestContract(t *testing.T) {
	coretest.TestStore(t, func(t *testing.T, clock core.Clock, detector core.Detector) core.Store {
		s, _ := newDatabase(t).open(t, clock, detector)
		return s
	})
}

func TestMigrateTwiceAndAtOnce(t *testing.T) {
	pool := newDatabase(t).connect(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := store.Migrate(context.Background(), pool); err != nil {
				t.Errorf("Migrate: %v", err)
			}
		})
	}
	wg.Wait()
	if err := store.Migrate(context.Background(), pool); err != nil {
		t.Errorf("Migrate again: %v", err)
	}
}

func TestRestartKeepsResults(t *testing.T) {
	ctx := context.Background()
	db := newDatabase(t)
	clock := newClock()
	before, pool := db.open(t, clock, rerunOnly)
	run := createRun(t, before, 1, 1, 2)
	shard, lease, err := before.Claim(ctx, "w1", ttl)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	result := core.Result{
		TestID: shard.Tests[0].ID, Outcome: core.OutcomeFailed, Duration: 3 * time.Nanosecond, Output: []byte("a\x00b"),
	}
	if _, err := before.Record(ctx, lease, []core.Result{result}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	pool.Close()

	after, _ := db.open(t, clock, rerunOnly)
	got, err := after.Run(ctx, run.ID)
	if err != nil || got.ID != run.ID || !got.Created.Equal(run.Created) {
		t.Errorf("Run = %+v, %v, want %+v", got, err, run)
	}
	executions, err := after.Executions(ctx, result.TestID)
	if err != nil || len(executions) != 1 {
		t.Fatalf("Executions = %+v, %v", executions, err)
	}
	if e := executions[0]; e.Outcome != result.Outcome || e.Duration != result.Duration ||
		string(e.Output) != string(result.Output) || e.TestID != result.TestID {
		t.Errorf("execution = %+v", e)
	}
	// The lease taken before the restart is still good.
	renewed, err := after.Heartbeat(ctx, lease, ttl)
	if err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	replies, err := after.Record(ctx, renewed, []core.Result{result, {TestID: shard.Tests[1].ID, Outcome: core.OutcomePassed}})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if replies[0].Receipt != core.ReceiptDuplicate || replies[1].Receipt != core.ReceiptRecorded {
		t.Errorf("replies = %+v", replies)
	}
}

// Claimers, heartbeats and the expiry of leases all run at once. No two claims
// may get the same attempt of a shard, and every test ends with exactly one
// recorded result, unless its shard was given up.
func TestConcurrentLeases(t *testing.T) {
	const shards, perShard = 100, 3
	ctx := context.Background()
	clock := newClock()
	s, _ := newDatabase(t).open(t, clock, rerunOnly)
	run := createRun(t, s, 0, shards, perShard)

	var (
		wg, expirer sync.WaitGroup
		claims      sync.Map
		accepted    atomic.Int64
		// The expirer can outpace a shard often enough for it to be given up.
		givenUp atomic.Int64
		done    = make(chan struct{})
	)
	expirer.Go(func() {
		for {
			select {
			case <-done:
				return
			default:
			}
			clock.Advance(ttl / 4)
			moved, err := s.ExpireLeases(ctx)
			if err != nil {
				t.Errorf("ExpireLeases: %v", err)
				return
			}
			for _, test := range moved {
				if test.State == core.StateFailed {
					givenUp.Add(1)
				}
			}
			time.Sleep(time.Millisecond)
		}
	})
	for range claimers {
		wg.Go(func() {
			for accepted.Load()+givenUp.Load() < shards*perShard && !t.Failed() {
				shard, lease, err := s.Claim(ctx, "w", ttl)
				if errors.Is(err, core.ErrNoWork) {
					time.Sleep(time.Millisecond)
					continue
				}
				if err != nil {
					t.Errorf("Claim: %v", err)
					return
				}
				key := fmt.Sprintf("%s/%d", shard.ID, lease.Attempt)
				if _, twice := claims.LoadOrStore(key, true); twice {
					t.Errorf("attempt %s was handed out twice", key)
				}
				for _, test := range shard.Tests {
					if renewed, err := s.Heartbeat(ctx, lease, ttl); err == nil {
						lease = renewed
					} else if !errors.Is(err, core.ErrLeaseLost) {
						t.Errorf("Heartbeat: %v", err)
					}
					results := []core.Result{{TestID: test.ID, Outcome: core.OutcomePassed}}
					for _, want := range []bool{true, false} {
						replies, err := s.Record(ctx, lease, results)
						if err != nil {
							t.Errorf("Record: %v", err)
							return
						}
						if replies[0].Receipt == core.ReceiptRecorded {
							accepted.Add(1)
							if !want {
								t.Errorf("test %s was recorded twice under one lease", test.ID)
							}
						}
					}
				}
			}
		})
	}
	wg.Wait()
	close(done)
	expirer.Wait()

	if got := accepted.Load() + givenUp.Load(); got != shards*perShard {
		t.Errorf("%d results accepted or given up, want %d", got, shards*perShard)
	}
	tests, err := s.Tests(ctx, run.ID)
	if err != nil {
		t.Fatalf("Tests: %v", err)
	}
	for _, test := range tests {
		executions, err := s.Executions(ctx, test.ID)
		passed := len(executions) == 1 && test.State == core.StatePassed
		lost := len(executions) == 0 && test.State == core.StateFailed
		if err != nil || (!passed && !lost) {
			t.Errorf("test %+v has %d executions, %v", test, len(executions), err)
		}
	}
}

// Runs that record the same test at the same moment must each see every outcome
// recorded before theirs, even when a call holds several tests.
func TestConcurrentRunsShareHistory(t *testing.T) {
	const runs, perShard = 16, 4
	ctx := context.Background()
	var (
		mu   sync.Mutex
		seen []int
	)
	spy := core.DetectorFunc(func(current, prior []core.Outcome, budget int) core.TestState {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, len(prior))
		return core.Decide(current, budget)
	})
	s, _ := newDatabase(t).open(t, newClock(), spy)
	for range runs {
		createRun(t, s, 0, 1, perShard)
	}

	var wg sync.WaitGroup
	for i := range runs {
		shard, lease, err := s.Claim(ctx, "w", ttl)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		var results []core.Result
		for _, test := range shard.Tests {
			results = append(results, core.Result{TestID: test.ID, Outcome: core.OutcomePassed})
		}
		// Opposite orders would deadlock if the locks followed the results.
		if i%2 == 1 {
			slices.Reverse(results)
		}
		wg.Go(func() {
			if _, err := s.Record(ctx, lease, results); err != nil {
				t.Errorf("Record: %v", err)
			}
		})
	}
	wg.Wait()

	slices.Sort(seen)
	var want []int
	for n := range runs {
		for range perShard {
			want = append(want, n)
		}
	}
	if !slices.Equal(seen, want) {
		t.Errorf("prior history lengths = %v, want %v", seen, want)
	}
}
