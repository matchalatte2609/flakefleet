// Package coretest holds the contract tests that every implementation of the
// core interfaces must pass, the fakes and the real ones alike.
package coretest

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

const ttl = 15 * time.Second

var binary = core.Binary{Path: "/suites/sample.test", Hash: "hash-1"}

// NewStore returns an empty store that uses the given clock and detector.
type NewStore func(t *testing.T, clock core.Clock, detector core.Detector) core.Store

// rerunOnly ignores history, so the contract does not depend on a detector.
var rerunOnly = core.DetectorFunc(func(current, _ []core.Outcome, budget int) core.TestState {
	return core.Decide(current, budget)
})

type fixture struct {
	t     *testing.T
	ctx   context.Context
	clock *core.FakeClock
	store core.Store
}

func setup(t *testing.T, newStore NewStore) fixture {
	t.Helper()
	clock := core.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	return fixture{t: t, ctx: context.Background(), clock: clock, store: newStore(t, clock, rerunOnly)}
}

// create makes a run with one shard per argument, each a list of test names.
func (f fixture) create(budget int, shards ...[]string) core.Run {
	f.t.Helper()
	return f.createSpec(spec(budget, shards...))
}

func spec(budget int, shards ...[]string) core.RunSpec {
	spec := core.RunSpec{Binary: binary, RerunBudget: budget}
	for _, names := range shards {
		var batch []core.Test
		for _, name := range names {
			batch = append(batch, core.Test{Name: name, Timeout: time.Second, Env: map[string]string{"K": name}})
		}
		spec.Shards = append(spec.Shards, batch)
	}
	return spec
}

func (f fixture) createSpec(spec core.RunSpec) core.Run {
	f.t.Helper()
	run, err := f.store.CreateRun(f.ctx, spec)
	if err != nil {
		f.t.Fatalf("CreateRun: %v", err)
	}
	return run
}

func (f fixture) claim(worker core.WorkerID) (core.Shard, core.Lease) {
	f.t.Helper()
	shard, lease, err := f.store.Claim(f.ctx, worker, ttl)
	if err != nil {
		f.t.Fatalf("Claim: %v", err)
	}
	return shard, lease
}

func (f fixture) noWork() {
	f.t.Helper()
	if _, _, err := f.store.Claim(f.ctx, "idle", ttl); !errors.Is(err, core.ErrNoWork) {
		f.t.Fatalf("Claim error = %v, want ErrNoWork", err)
	}
}

// record reports one outcome and checks the answer.
func (f fixture) record(lease core.Lease, id core.TestID, outcome core.Outcome, want core.Receipt, state core.TestState) {
	f.t.Helper()
	got, err := f.store.Record(f.ctx, lease, []core.Result{{TestID: id, Outcome: outcome}})
	if err != nil {
		f.t.Fatalf("Record: %v", err)
	}
	if len(got) != 1 || got[0].Receipt != want || got[0].State != state || got[0].RunID == "" {
		f.t.Fatalf("Record = %+v, want %s and %s with a run ID", got, want, state)
	}
}

func (f fixture) expire() []core.TestStatus {
	f.t.Helper()
	requeued, err := f.store.ExpireLeases(f.ctx)
	if err != nil {
		f.t.Fatalf("ExpireLeases: %v", err)
	}
	return requeued
}

func names(tests []core.Test) []string {
	var out []string
	for _, t := range tests {
		out = append(out, t.Name)
	}
	return out
}

// TestStore runs the contract of core.Store.
func TestStore(t *testing.T, newStore NewStore) {
	cases := map[string]func(fixture){
		"create and read back":        createAndRead,
		"claim in creation order":     claimOrder,
		"record a pass":               recordPass,
		"rerun until flaky":           rerunUntilFlaky,
		"budget used up":              budgetUsedUp,
		"expiry and fencing":          expiryAndFencing,
		"heartbeat keeps the lease":   heartbeat,
		"unknown ids":                 unknownIDs,
		"history across runs":         history,
		"latest durations":            latestDurations,
		"trace parent reaches claims": traceParent,
		"concurrent claims":           concurrentClaims,
		"part done shard is requeued": partDone,
		"given up after expiries":     givenUp,
		"only expiries count":         onlyExpiriesCount,
		"given up with a rerun due":   givenUpWithRerunDue,

		"cached passes are skipped":      cacheSkips,
		"only clean passes are cached":   onlyCleanPasses,
		"cache key":                      cacheKey,
		"failure removes a cached pass":  failureUncaches,
		"cache under concurrent records": cacheConcurrent,

		"abort":                      abort,
		"abort unknown run":          abortUnknown,
		"abort while workers report": abortConcurrent,
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) { run(setup(t, newStore)) })
	}
	t.Run("detector can keep a pass out of the cache", func(t *testing.T) { detectorUncached(t, newStore) })
	t.Run("detector sees prior runs", func(t *testing.T) { detectorPrior(t, newStore) })
}

func createAndRead(f fixture) {
	created := f.create(3, []string{"TestA", "TestB"}, []string{"TestC"})

	got, err := f.store.Run(f.ctx, created.ID)
	if err != nil {
		f.t.Fatalf("Run: %v", err)
	}
	if got.BinaryHash != binary.Hash || got.RerunBudget != 3 || !got.Created.Equal(f.clock.Now()) {
		f.t.Errorf("Run = %+v", got)
	}
	tests, err := f.store.Tests(f.ctx, created.ID)
	if err != nil {
		f.t.Fatalf("Tests: %v", err)
	}
	var seen []string
	ids := map[core.TestID]bool{}
	for _, s := range tests {
		seen = append(seen, s.Name)
		ids[s.ID] = true
		if s.State != core.StateQueued || s.RunID != created.ID || s.Worker != "" {
			f.t.Errorf("new test = %+v", s)
		}
	}
	if want := []string{"TestA", "TestB", "TestC"}; !slices.Equal(seen, want) || len(ids) != 3 {
		f.t.Errorf("tests = %v with %d distinct ids, want %v", seen, len(ids), want)
	}
}

func claimOrder(f fixture) {
	run := f.create(0, []string{"TestA"}, []string{"TestB"})
	first, lease := f.claim("w1")
	second, _ := f.claim("w2")
	f.noWork()

	if first.RunID != run.ID || first.Binary != binary || !slices.Equal(names(first.Tests), []string{"TestA"}) {
		f.t.Errorf("first shard = %+v", first)
	}
	if !slices.Equal(names(second.Tests), []string{"TestB"}) || first.ID == second.ID {
		f.t.Errorf("second shard = %+v", second)
	}
	if got := first.Tests[0]; got.Timeout != time.Second || got.Env["K"] != "TestA" || got.ID == "" {
		f.t.Errorf("claimed test = %+v", got)
	}
	if lease.ShardID != first.ID || lease.Attempt < 1 || lease.Worker != "w1" || !lease.Expires.Equal(f.clock.Now().Add(ttl)) {
		f.t.Errorf("lease = %+v", lease)
	}
}

func recordPass(f fixture) {
	f.create(5, []string{"TestA"})
	shard, lease := f.claim("w1")
	id := shard.Tests[0].ID

	f.record(lease, id, core.OutcomePassed, core.ReceiptRecorded, core.StatePassed)
	f.record(lease, id, core.OutcomeFailed, core.ReceiptDuplicate, core.StatePassed)
	f.noWork()

	if _, err := f.store.Heartbeat(f.ctx, lease, ttl); !errors.Is(err, core.ErrLeaseLost) {
		f.t.Errorf("Heartbeat on a finished shard = %v, want ErrLeaseLost", err)
	}
	got, err := f.store.Executions(f.ctx, id)
	if err != nil {
		f.t.Fatalf("Executions: %v", err)
	}
	if len(got) != 1 || got[0].Outcome != core.OutcomePassed || got[0].Worker != "w1" || got[0].Attempt != lease.Attempt {
		f.t.Errorf("Executions = %+v", got)
	}
}

func rerunUntilFlaky(f fixture) {
	f.create(5, []string{"TestA"})
	shard, first := f.claim("w1")
	id := shard.Tests[0].ID
	f.record(first, id, core.OutcomeFailed, core.ReceiptRecorded, core.StateQueued)

	_, second := f.claim("w2")
	if second.Attempt <= first.Attempt {
		f.t.Fatalf("attempt went from %d to %d", first.Attempt, second.Attempt)
	}
	// A retry of the first report must not count as the rerun.
	f.record(first, id, core.OutcomeFailed, core.ReceiptDuplicate, core.StateLeased)
	f.record(second, id, core.OutcomePassed, core.ReceiptRecorded, core.StateFlaky)
	f.noWork()
}

func budgetUsedUp(f fixture) {
	f.create(1, []string{"TestA"})
	shard, lease := f.claim("w1")
	id := shard.Tests[0].ID
	f.record(lease, id, core.OutcomeFailed, core.ReceiptRecorded, core.StateQueued)

	_, lease = f.claim("w1")
	f.record(lease, id, core.OutcomeTimedOut, core.ReceiptRecorded, core.StateTimedOut)
	f.noWork()
}

func expiryAndFencing(f fixture) {
	f.create(5, []string{"TestA"})
	shard, old := f.claim("w1")
	id := shard.Tests[0].ID

	f.clock.Advance(ttl - time.Second)
	if got := f.expire(); len(got) != 0 {
		f.t.Fatalf("expired early: %+v", got)
	}
	f.clock.Advance(time.Second)
	got := f.expire()
	if len(got) != 1 || got[0].ID != id || got[0].State != core.StateQueued {
		f.t.Fatalf("ExpireLeases = %+v", got)
	}
	// Rejected both before and after somebody else claims the shard.
	f.record(old, id, core.OutcomePassed, core.ReceiptStale, core.StateQueued)
	_, current := f.claim("w2")
	f.record(old, id, core.OutcomePassed, core.ReceiptStale, core.StateLeased)
	if _, err := f.store.Heartbeat(f.ctx, old, ttl); !errors.Is(err, core.ErrLeaseLost) {
		f.t.Errorf("Heartbeat with an old lease = %v, want ErrLeaseLost", err)
	}
	f.record(current, id, core.OutcomePassed, core.ReceiptRecorded, core.StatePassed)
}

func heartbeat(f fixture) {
	f.create(5, []string{"TestA"})
	shard, lease := f.claim("w1")

	f.clock.Advance(ttl - time.Second)
	renewed, err := f.store.Heartbeat(f.ctx, lease, ttl)
	if err != nil {
		f.t.Fatalf("Heartbeat: %v", err)
	}
	if !renewed.Expires.Equal(f.clock.Now().Add(ttl)) {
		f.t.Errorf("renewed lease expires %v", renewed.Expires)
	}
	f.clock.Advance(ttl - time.Second)
	if got := f.expire(); len(got) != 0 {
		f.t.Fatalf("expired a renewed lease: %+v", got)
	}
	// Past expiry but not yet taken back: the lease is still held.
	f.clock.Advance(time.Minute)
	f.record(renewed, shard.Tests[0].ID, core.OutcomePassed, core.ReceiptRecorded, core.StatePassed)
}

func partDone(f fixture) {
	f.create(5, []string{"TestA", "TestB"})
	shard, lease := f.claim("w1")
	f.record(lease, shard.Tests[0].ID, core.OutcomePassed, core.ReceiptRecorded, core.StatePassed)

	f.clock.Advance(ttl)
	if got := f.expire(); len(got) != 1 || got[0].Name != "TestB" {
		f.t.Fatalf("ExpireLeases = %+v, want only TestB", got)
	}
	again, _ := f.claim("w2")
	if !slices.Equal(names(again.Tests), []string{"TestB"}) {
		f.t.Errorf("requeued shard holds %v, want [TestB]", names(again.Tests))
	}
}

// lapse lets every lease run out and returns what ExpireLeases moved.
func (f fixture) lapse() []core.TestStatus {
	f.t.Helper()
	f.clock.Advance(ttl)
	return f.expire()
}

// states maps each name in tests to its state.
func states(tests []core.TestStatus) map[string]core.TestState {
	out := map[string]core.TestState{}
	for _, t := range tests {
		out[t.Name] = t.State
	}
	return out
}

func (f fixture) wantStates(got []core.TestStatus, want map[string]core.TestState) {
	f.t.Helper()
	if len(got) != len(want) || !maps.Equal(states(got), want) {
		f.t.Fatalf("tests = %+v, want %v", got, want)
	}
}

// expireTimes claims and abandons the next shard n times, expecting its tests
// to be queued again each time.
func (f fixture) expireTimes(n int) {
	f.t.Helper()
	for range n {
		shard, _ := f.claim("doomed")
		got := f.lapse()
		if len(got) != len(shard.Tests) {
			f.t.Fatalf("ExpireLeases = %+v, want the %d claimed tests", got, len(shard.Tests))
		}
		for _, s := range got {
			if s.State != core.StateQueued || s.Worker != "doomed" {
				f.t.Fatalf("ExpireLeases = %+v, want QUEUED from doomed", got)
			}
		}
	}
}

func givenUp(f fixture) {
	run := f.create(5, []string{"TestA", "TestB"}, []string{"TestC"})
	f.expireTimes(core.MaxExpiries - 1)

	// The last lease gets one result before it expires.
	shard, lease := f.claim("w1")
	f.record(lease, shard.Tests[0].ID, core.OutcomePassed, core.ReceiptRecorded, core.StatePassed)
	f.wantStates(f.lapse(), map[string]core.TestState{"TestB": core.StateFailed})

	lost := shard.Tests[1].ID
	f.record(lease, lost, core.OutcomePassed, core.ReceiptStale, core.StateFailed)
	if got, err := f.store.Executions(f.ctx, lost); err != nil || len(got) != 0 {
		f.t.Errorf("Executions of a test given up = %+v, %v, want none", got, err)
	}

	// The count belongs to the shard, so the other one starts from zero.
	f.expireTimes(1)
	other, otherLease := f.claim("w2")
	if !slices.Equal(names(other.Tests), []string{"TestC"}) {
		f.t.Fatalf("claimed %v, want [TestC]", names(other.Tests))
	}
	f.record(otherLease, other.Tests[0].ID, core.OutcomePassed, core.ReceiptRecorded, core.StatePassed)
	f.noWork()
	if got := f.lapse(); len(got) != 0 {
		f.t.Errorf("ExpireLeases with nothing held = %+v", got)
	}
	tests, err := f.store.Tests(f.ctx, run.ID)
	if err != nil {
		f.t.Fatalf("Tests: %v", err)
	}
	f.wantStates(tests, map[string]core.TestState{
		"TestA": core.StatePassed, "TestB": core.StateFailed, "TestC": core.StatePassed,
	})
}

func onlyExpiriesCount(f fixture) {
	f.create(2*core.MaxExpiries, []string{"TestA"})
	// More claims and reruns than the shard is allowed expiries.
	for range core.MaxExpiries + 1 {
		shard, lease := f.claim("w1")
		f.record(lease, shard.Tests[0].ID, core.OutcomeFailed, core.ReceiptRecorded, core.StateQueued)
	}
	// Heartbeats neither count nor start the count again.
	for range core.MaxExpiries - 1 {
		_, lease := f.claim("w1")
		if _, err := f.store.Heartbeat(f.ctx, lease, ttl); err != nil {
			f.t.Fatalf("Heartbeat: %v", err)
		}
		f.wantStates(f.lapse(), map[string]core.TestState{"TestA": core.StateQueued})
	}
	f.claim("w1")
	f.wantStates(f.lapse(), map[string]core.TestState{"TestA": core.StateFailed})
	f.noWork()
}

func givenUpWithRerunDue(f fixture) {
	f.create(5, []string{"TestA", "TestB"})
	f.expireTimes(core.MaxExpiries - 1)

	shard, lease := f.claim("w1")
	f.record(lease, shard.Tests[0].ID, core.OutcomeFailed, core.ReceiptRecorded, core.StateQueued)
	// TestA has reported, so it keeps its rerun. TestB never has.
	f.wantStates(f.lapse(), map[string]core.TestState{"TestB": core.StateFailed})

	again, _ := f.claim("w2")
	if !slices.Equal(names(again.Tests), []string{"TestA"}) {
		f.t.Fatalf("claimed %v, want [TestA]", names(again.Tests))
	}
	// The shard has no expiries left.
	f.wantStates(f.lapse(), map[string]core.TestState{"TestA": core.StateFailed})
	f.noWork()
}

func unknownIDs(f fixture) {
	f.create(5, []string{"TestA"}, []string{"TestB"})
	mine, lease := f.claim("w1")
	other, _ := f.claim("w2")

	_, runErr := f.store.Run(f.ctx, "999999")
	_, testsErr := f.store.Tests(f.ctx, "999999")
	_, execErr := f.store.Executions(f.ctx, "999999")
	// A test of another shard spoils the whole call.
	_, recordErr := f.store.Record(f.ctx, lease, []core.Result{
		{TestID: mine.Tests[0].ID, Outcome: core.OutcomePassed},
		{TestID: other.Tests[0].ID, Outcome: core.OutcomePassed},
	})
	for name, err := range map[string]error{"Run": runErr, "Tests": testsErr, "Executions": execErr, "Record": recordErr} {
		if !errors.Is(err, core.ErrNotFound) {
			f.t.Errorf("%s error = %v, want ErrNotFound", name, err)
		}
	}
	f.record(lease, mine.Tests[0].ID, core.OutcomePassed, core.ReceiptRecorded, core.StatePassed)
}

func history(f fixture) {
	for _, outcome := range []core.Outcome{core.OutcomePassed, core.OutcomeFailed} {
		f.create(0, []string{"TestA"})
		shard, lease := f.claim("w1")
		if _, err := f.store.Record(f.ctx, lease, []core.Result{{TestID: shard.Tests[0].ID, Outcome: outcome}}); err != nil {
			f.t.Fatalf("Record: %v", err)
		}
	}
	got, err := f.store.History(f.ctx, binary.Hash, "TestA")
	if err != nil {
		f.t.Fatalf("History: %v", err)
	}
	if want := []core.Outcome{core.OutcomePassed, core.OutcomeFailed}; !slices.Equal(got, want) {
		f.t.Errorf("History = %v, want %v", got, want)
	}
	if other, err := f.store.History(f.ctx, "hash-2", "TestA"); err != nil || len(other) != 0 {
		f.t.Errorf("History of another binary = %v, %v", other, err)
	}
}

func detectorPrior(t *testing.T, newStore NewStore) {
	var seen [][]core.Outcome
	spy := core.DetectorFunc(func(current, prior []core.Outcome, budget int) core.TestState {
		seen = append(seen, slices.Clone(prior))
		return core.Decide(current, budget)
	})
	f := setup(t, newStore)
	f.store = newStore(t, f.clock, spy)

	for range 2 {
		f.create(0, []string{"TestA"})
		shard, lease := f.claim("w1")
		f.record(lease, shard.Tests[0].ID, core.OutcomePassed, core.ReceiptRecorded, core.StatePassed)
	}
	if len(seen) != 2 || len(seen[0]) != 0 || !slices.Equal(seen[1], []core.Outcome{core.OutcomePassed}) {
		t.Errorf("prior outcomes seen = %v", seen)
	}
}

func concurrentClaims(f fixture) {
	const claimers = 32
	shards := make([][]string, 100)
	for i := range shards {
		shards[i] = []string{"TestA"}
	}
	f.create(0, shards...)

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		claimed = map[core.ShardID]int{}
	)
	for range claimers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				shard, _, err := f.store.Claim(f.ctx, "w", ttl)
				if errors.Is(err, core.ErrNoWork) {
					return
				}
				if err != nil {
					f.t.Errorf("Claim: %v", err)
					return
				}
				mu.Lock()
				claimed[shard.ID]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(claimed) != len(shards) {
		f.t.Errorf("claimed %d shards, want %d", len(claimed), len(shards))
	}
	for id, n := range claimed {
		if n != 1 {
			f.t.Errorf("shard %s was held %d times", id, n)
		}
	}
}

func latestDurations(f fixture) {
	for _, took := range []time.Duration{3 * time.Second, time.Second} {
		f.create(0, []string{"TestA", "TestB"})
		shard, lease := f.claim("w1")
		result := core.Result{TestID: shard.Tests[0].ID, Outcome: core.OutcomePassed, Duration: took}
		if _, err := f.store.Record(f.ctx, lease, []core.Result{result}); err != nil {
			f.t.Fatalf("Record: %v", err)
		}
	}
	// TestB never ran, and the later TestA is the one that counts.
	want := map[string]time.Duration{"TestA": time.Second}
	if got, err := f.store.Durations(f.ctx, binary.Hash); err != nil || !maps.Equal(got, want) {
		f.t.Errorf("Durations = %v, %v, want %v", got, err, want)
	}
	if other, err := f.store.Durations(f.ctx, "hash-2"); err != nil || len(other) != 0 {
		f.t.Errorf("Durations of another binary = %v, %v", other, err)
	}
}

func traceParent(f fixture) {
	const parent = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	spec := core.RunSpec{Binary: binary, Shards: [][]core.Test{{{Name: "TestA"}}}, TraceParent: parent}
	if _, err := f.store.CreateRun(f.ctx, spec); err != nil {
		f.t.Fatalf("CreateRun: %v", err)
	}
	if shard, _ := f.claim("w1"); shard.TraceParent != parent {
		f.t.Errorf("TraceParent = %q, want %q", shard.TraceParent, parent)
	}
}
