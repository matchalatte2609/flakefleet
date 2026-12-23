// Package fake holds in-memory versions of the core interfaces.
package fake

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// Store is a core.Store that keeps everything in memory.
type Store struct {
	clock    core.Clock
	detector core.Detector

	mu     sync.Mutex
	runs   map[core.RunID]*run
	tests  map[core.TestID]*test
	shards []*shard // in creation order, which is claim order
	// history holds every recorded outcome, oldest first.
	history []historyEntry
	// cache holds the core.CacheKey of every test that has a clean pass and no
	// failure or timeout recorded since.
	cache map[string]bool
}

var (
	_ core.Store   = (*Store)(nil)
	_ core.Aborter = (*Store)(nil)
)

type run struct {
	core.Run
	traceParent string
	tests       []*test
}

type test struct {
	spec       core.Test
	status     core.TestStatus
	shard      *shard
	executions []core.Execution
}

type shard struct {
	id      core.ShardID
	run     *run
	binary  core.Binary
	tests   []*test
	attempt int64
	held    bool
	expires time.Time
	// expiries counts the leases that have expired.
	expiries int
	// recorded holds the (attempt, test) pairs that already have a result.
	recorded map[recordKey]bool
}

type recordKey struct {
	attempt int64
	test    core.TestID
}

type historyEntry struct {
	run        core.RunID
	hash, name string
	outcome    core.Outcome
	duration   time.Duration
}

// NewStore returns an empty Store.
func NewStore(clock core.Clock, detector core.Detector) *Store {
	return &Store{
		clock:    clock,
		detector: detector,
		runs:     map[core.RunID]*run{},
		tests:    map[core.TestID]*test{},
		cache:    map[string]bool{},
	}
}

// CreateRun implements core.Runs.
func (s *Store) CreateRun(_ context.Context, spec core.RunSpec) (core.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r := &run{traceParent: spec.TraceParent, Run: core.Run{
		ID:          core.RunID(strconv.Itoa(len(s.runs) + 1)),
		BinaryHash:  spec.Binary.Hash,
		RerunBudget: spec.RerunBudget,
		Created:     s.clock.Now(),
	}}
	s.runs[r.ID] = r

	// The loop below reuses the name spec.
	useCache := spec.UseCache
	for _, batch := range spec.Shards {
		if len(batch) == 0 {
			continue
		}
		sh := &shard{
			id:       core.ShardID(strconv.Itoa(len(s.shards) + 1)),
			run:      r,
			binary:   spec.Binary,
			recorded: map[recordKey]bool{},
		}
		for _, spec := range batch {
			spec.ID = core.TestID(strconv.Itoa(len(s.tests) + 1))
			spec.Env = maps.Clone(spec.Env)
			t := &test{
				spec:   spec,
				shard:  sh,
				status: core.TestStatus{ID: spec.ID, RunID: r.ID, Name: spec.Name, State: core.StateQueued},
			}
			// A shard whose tests are all cached has none QUEUED, so it is
			// never claimed.
			if spec := t.spec; useCache && s.cache[core.CacheKey(r.BinaryHash, spec.Name, spec.Env)] {
				t.status.State = core.StatePassed
				t.status.Cached = true
			}
			s.tests[spec.ID] = t
			sh.tests = append(sh.tests, t)
			r.tests = append(r.tests, t)
		}
		s.shards = append(s.shards, sh)
	}
	return r.Run, nil
}

// Claim implements core.Queue.
func (s *Store) Claim(_ context.Context, worker core.WorkerID, ttl time.Duration) (core.Shard, core.Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, sh := range s.shards {
		if sh.held || !sh.hasTestIn(core.StateQueued) {
			continue
		}
		sh.attempt++
		sh.held = true
		sh.expires = s.clock.Now().Add(ttl)

		out := core.Shard{ID: sh.id, RunID: sh.run.ID, Binary: sh.binary, TraceParent: sh.run.traceParent}
		for _, t := range sh.tests {
			if t.status.State != core.StateQueued {
				continue
			}
			t.status.State = core.StateLeased
			t.status.Worker = worker
			spec := t.spec
			spec.Env = maps.Clone(spec.Env)
			out.Tests = append(out.Tests, spec)
		}
		return out, core.Lease{ShardID: sh.id, Attempt: sh.attempt, Worker: worker, Expires: sh.expires}, nil
	}
	return core.Shard{}, core.Lease{}, core.ErrNoWork
}

// Heartbeat implements core.Queue.
func (s *Store) Heartbeat(_ context.Context, lease core.Lease, ttl time.Duration) (core.Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sh := s.shard(lease.ShardID)
	if sh == nil || !sh.holds(lease) {
		return core.Lease{}, core.ErrLeaseLost
	}
	sh.expires = s.clock.Now().Add(ttl)
	lease.Expires = sh.expires
	return lease, nil
}

// Record implements core.Queue.
func (s *Store) Record(_ context.Context, lease core.Lease, results []core.Result) ([]core.Recorded, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sh := s.shard(lease.ShardID)
	if sh == nil {
		return nil, fmt.Errorf("shard %q: %w", lease.ShardID, core.ErrNotFound)
	}
	// Check every result before changing anything.
	for _, res := range results {
		if t := s.tests[res.TestID]; t == nil || t.shard != sh {
			return nil, fmt.Errorf("test %q in shard %q: %w", res.TestID, sh.id, core.ErrNotFound)
		}
	}

	out := make([]core.Recorded, len(results))
	for i, res := range results {
		t := s.tests[res.TestID]
		key := recordKey{lease.Attempt, res.TestID}
		switch {
		case sh.recorded[key]:
			out[i].Receipt = core.ReceiptDuplicate
		case !sh.holds(lease) || t.status.State != core.StateLeased:
			out[i].Receipt = core.ReceiptStale
		default:
			out[i].Receipt = core.ReceiptRecorded
			sh.recorded[key] = true
			s.record(t, lease, res)
			if !sh.hasTestIn(core.StateLeased) {
				sh.held = false
			}
		}
		out[i].RunID = t.status.RunID
		out[i].State = t.status.State
	}
	return out, nil
}

func (s *Store) record(t *test, lease core.Lease, res core.Result) {
	r := t.shard.run
	res.Output = bytes.Clone(res.Output)
	t.executions = append(t.executions, core.Execution{
		Result:     res,
		Worker:     lease.Worker,
		Attempt:    lease.Attempt,
		RecordedAt: s.clock.Now(),
	})
	s.history = append(s.history, historyEntry{r.ID, r.BinaryHash, t.spec.Name, res.Outcome, res.Duration})

	current := make([]core.Outcome, len(t.executions))
	for i, e := range t.executions {
		current[i] = e.Outcome
	}
	var prior []core.Outcome
	for _, h := range s.history {
		if h.run != r.ID && h.hash == r.BinaryHash && h.name == t.spec.Name {
			prior = append(prior, h.outcome)
		}
	}
	t.status.State = s.detector.Decide(current, prior, r.RerunBudget)

	failed := func(o core.Outcome) bool { return o != core.OutcomePassed }
	key := core.CacheKey(r.BinaryHash, t.spec.Name, t.spec.Env)
	switch {
	case failed(res.Outcome):
		delete(s.cache, key)
	case t.status.State == core.StatePassed && !slices.ContainsFunc(current, failed):
		s.cache[key] = true
	}
}

// Abort implements core.Aborter.
func (s *Store) Abort(_ context.Context, id core.RunID) ([]core.TestStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r := s.runs[id]
	if r == nil {
		return nil, fmt.Errorf("run %q: %w", id, core.ErrNotFound)
	}
	var aborted []core.TestStatus
	for _, t := range r.tests {
		t.shard.held = false
		if !t.status.State.Final() {
			t.status.State = core.StateTimedOut
			aborted = append(aborted, t.status)
		}
	}
	return aborted, nil
}

// ExpireLeases implements core.Queue.
func (s *Store) ExpireLeases(context.Context) ([]core.TestStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clock.Now()
	var moved []core.TestStatus
	for _, sh := range s.shards {
		if !sh.held || now.Before(sh.expires) {
			continue
		}
		sh.held = false
		sh.expiries++
		next := core.StateQueued
		if sh.expiries >= core.MaxExpiries {
			next = core.StateFailed
		}
		for _, t := range sh.tests {
			if t.status.State == core.StateLeased {
				t.status.State = next
				moved = append(moved, t.status)
			}
		}
	}
	return moved, nil
}

// Run implements core.Runs.
func (s *Store) Run(_ context.Context, id core.RunID) (core.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r := s.runs[id]
	if r == nil {
		return core.Run{}, fmt.Errorf("run %q: %w", id, core.ErrNotFound)
	}
	return r.Run, nil
}

// Tests implements core.Runs.
func (s *Store) Tests(_ context.Context, id core.RunID) ([]core.TestStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r := s.runs[id]
	if r == nil {
		return nil, fmt.Errorf("run %q: %w", id, core.ErrNotFound)
	}
	out := make([]core.TestStatus, len(r.tests))
	for i, t := range r.tests {
		out[i] = t.status
	}
	return out, nil
}

// Executions implements core.Runs.
func (s *Store) Executions(_ context.Context, id core.TestID) ([]core.Execution, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	t := s.tests[id]
	if t == nil {
		return nil, fmt.Errorf("test %q: %w", id, core.ErrNotFound)
	}
	out := slices.Clone(t.executions)
	for i := range out {
		out[i].Output = bytes.Clone(out[i].Output)
	}
	return out, nil
}

// History implements core.Runs.
func (s *Store) History(_ context.Context, binaryHash, testName string) ([]core.Outcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var out []core.Outcome
	for _, h := range s.history {
		if h.hash == binaryHash && h.name == testName {
			out = append(out, h.outcome)
		}
	}
	return out, nil
}

// Durations implements core.Runs.
func (s *Store) Durations(_ context.Context, binaryHash string) (map[string]time.Duration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := map[string]time.Duration{}
	for _, h := range s.history {
		if h.hash == binaryHash {
			out[h.name] = h.duration
		}
	}
	return out, nil
}

func (s *Store) shard(id core.ShardID) *shard {
	for _, sh := range s.shards {
		if sh.id == id {
			return sh
		}
	}
	return nil
}

func (sh *shard) holds(lease core.Lease) bool {
	return sh.held && sh.attempt == lease.Attempt
}

func (sh *shard) hasTestIn(state core.TestState) bool {
	return slices.ContainsFunc(sh.tests, func(t *test) bool { return t.status.State == state })
}
