package coretest

import (
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// createCached makes a run that takes what it can from the cache.
func (f fixture) createCached(budget int, shards ...[]string) core.Run {
	f.t.Helper()
	s := spec(budget, shards...)
	s.UseCache = true
	return f.createSpec(s)
}

func (f fixture) tests(id core.RunID) []core.TestStatus {
	f.t.Helper()
	tests, err := f.store.Tests(f.ctx, id)
	if err != nil {
		f.t.Fatalf("Tests: %v", err)
	}
	return tests
}

// finish claims the next shard and reports the same outcome for all its tests.
func (f fixture) finish(outcome core.Outcome) core.Shard {
	f.t.Helper()
	shard, lease := f.claim("w1")
	var results []core.Result
	for _, t := range shard.Tests {
		results = append(results, core.Result{TestID: t.ID, Outcome: outcome})
	}
	if _, err := f.store.Record(f.ctx, lease, results); err != nil {
		f.t.Fatalf("Record: %v", err)
	}
	return shard
}

// wantCached checks which tests of a run came from the cache, and that each of
// those is a pass nobody ran while every other test is queued.
func (f fixture) wantCached(run core.Run, want ...string) {
	f.t.Helper()
	var got []string
	for _, s := range f.tests(run.ID) {
		if !s.Cached {
			if s.State != core.StateQueued {
				f.t.Errorf("test that is not cached = %+v, want QUEUED", s)
			}
			continue
		}
		got = append(got, s.Name)
		if s.State != core.StatePassed || s.Worker != "" {
			f.t.Errorf("cached test = %+v", s)
		}
		if executions, err := f.store.Executions(f.ctx, s.ID); err != nil || len(executions) != 0 {
			f.t.Errorf("Executions of a cached test = %+v, %v, want none", executions, err)
		}
	}
	if !slices.Equal(got, want) {
		f.t.Fatalf("cached tests = %v, want %v", got, want)
	}
}

func cacheSkips(f fixture) {
	// The first run does not use the cache, and its passes are remembered.
	f.create(5, []string{"TestA", "TestB"}, []string{"TestC"})
	f.finish(core.OutcomePassed)
	f.finish(core.OutcomePassed)

	// Every test is cached, so the run is finished and nothing can be claimed.
	f.wantCached(f.createCached(5, []string{"TestA", "TestB"}, []string{"TestC"}), "TestA", "TestB", "TestC")
	f.noWork()

	// A shard with nothing to run is passed over, and a part cached one holds
	// only what is left.
	run := f.createCached(5, []string{"TestA"}, []string{"TestB", "TestNew"})
	f.wantCached(run, "TestA", "TestB")
	shard, lease := f.claim("w1")
	if !slices.Equal(names(shard.Tests), []string{"TestNew"}) {
		f.t.Fatalf("claimed %v, want [TestNew]", names(shard.Tests))
	}
	f.noWork()
	f.record(lease, shard.Tests[0].ID, core.OutcomePassed, core.ReceiptRecorded, core.StatePassed)
	if _, err := f.store.Heartbeat(f.ctx, lease, ttl); !errors.Is(err, core.ErrLeaseLost) {
		f.t.Errorf("Heartbeat on a finished shard = %v, want ErrLeaseLost", err)
	}
	f.noWork()
	if got := f.lapse(); len(got) != 0 {
		f.t.Errorf("ExpireLeases = %+v, want none", got)
	}

	// A run that does not ask for the cache runs everything.
	f.wantCached(f.create(5, []string{"TestA"}))
}

func onlyCleanPasses(f fixture) {
	f.create(1, []string{"TestFlaky"}, []string{"TestFails"}, []string{"TestHangs"})
	f.finish(core.OutcomeFailed)
	f.finish(core.OutcomeFailed)
	f.finish(core.OutcomeTimedOut)
	// The reruns, in shard order.
	f.finish(core.OutcomePassed)
	f.finish(core.OutcomeFailed)
	f.finish(core.OutcomeTimedOut)
	f.noWork()

	f.wantCached(f.createCached(1, []string{"TestFlaky", "TestFails", "TestHangs"}))
}

func cacheKey(f fixture) {
	f.create(0, []string{"TestA"})
	f.finish(core.OutcomePassed)

	for name, change := range map[string]func(*core.RunSpec){
		"binary hash": func(s *core.RunSpec) { s.Binary.Hash = "hash-2" },
		"test name":   func(s *core.RunSpec) { s.Shards[0][0].Name = "TestB" },
		"environment": func(s *core.RunSpec) { s.Shards[0][0].Env = map[string]string{"K": "other"} },
		"extra entry": func(s *core.RunSpec) { s.Shards[0][0].Env = map[string]string{"K": "TestA", "L": ""} },
	} {
		s := spec(0, []string{"TestA"})
		s.UseCache = true
		change(&s)
		if got := f.tests(f.createSpec(s).ID); got[0].Cached || got[0].State != core.StateQueued {
			f.t.Errorf("with another %s the test is %+v, want QUEUED", name, got[0])
		}
	}

	// The binary's path and the timeout are not part of the key.
	s := spec(0, []string{"TestA"})
	s.UseCache = true
	s.Binary.Path = "/elsewhere/sample.test"
	s.Shards[0][0].Timeout = 0
	if got := f.tests(f.createSpec(s).ID); !got[0].Cached {
		f.t.Errorf("the same key gave %+v, want a cached pass", got[0])
	}
}

func failureUncaches(f fixture) {
	for _, outcome := range []core.Outcome{core.OutcomeFailed, core.OutcomeTimedOut} {
		f.create(0, []string{"TestA", "TestB"})
		f.finish(core.OutcomePassed)
		f.wantCached(f.createCached(0, []string{"TestA", "TestB"}), "TestA", "TestB")

		// One failure, with a rerun still due, is enough.
		f.create(1, []string{"TestA"})
		shard, lease := f.claim("w1")
		f.record(lease, shard.Tests[0].ID, outcome, core.ReceiptRecorded, core.StateQueued)
		run := f.createCached(0, []string{"TestA", "TestB"})
		f.wantCached(run, "TestB")

		// The rerun passes, which makes it flaky rather than clean.
		f.record(f.claimLease(), shard.Tests[0].ID, core.OutcomePassed, core.ReceiptRecorded, core.StateFlaky)
		f.wantStates(f.tests(f.createCached(0, []string{"TestB"}).ID), map[string]core.TestState{"TestB": core.StatePassed})
		f.finish(core.OutcomePassed) // TestA of the run made above.

		// That later clean pass counts again.
		f.wantCached(f.createCached(0, []string{"TestA"}), "TestA")
		f.noWork()
	}
}

func (f fixture) claimLease() core.Lease {
	f.t.Helper()
	_, lease := f.claim("w1")
	return lease
}

func detectorUncached(t *testing.T, newStore NewStore) {
	// A detector that knows better than one clean pass, as one with history does.
	flaky := core.DetectorFunc(func(_, _ []core.Outcome, _ int) core.TestState { return core.StateFlaky })
	f := setup(t, newStore)
	f.store = newStore(t, f.clock, flaky)
	f.create(0, []string{"TestA"})
	f.finish(core.OutcomePassed)
	f.wantCached(f.createCached(0, []string{"TestA"}))
}

// Passes and failures of one key arrive at once while runs are being created
// from the cache. Every run must be consistent, and whatever is recorded last
// must decide.
func cacheConcurrent(f fixture) {
	const recorders = 16
	f.create(0, []string{"TestA"})
	f.finish(core.OutcomePassed)

	type claimed struct {
		lease core.Lease
		id    core.TestID
	}
	var claims []claimed
	for range recorders {
		f.create(0, []string{"TestA"})
		shard, lease := f.claim("w1")
		claims = append(claims, claimed{lease, shard.Tests[0].ID})
	}

	// Two tests with one key, which every run must see the same way.
	twice := spec(0, []string{"TestA"}, []string{"TestA"})
	twice.UseCache = true
	var (
		wg   sync.WaitGroup
		runs = make([]core.Run, recorders)
	)
	for i, c := range claims {
		outcome := core.OutcomePassed
		if i%2 == 1 {
			outcome = core.OutcomeFailed
		}
		wg.Go(func() {
			if _, err := f.store.Record(f.ctx, c.lease, []core.Result{{TestID: c.id, Outcome: outcome}}); err != nil {
				f.t.Errorf("Record: %v", err)
			}
		})
		wg.Go(func() {
			var err error
			if runs[i], err = f.store.CreateRun(f.ctx, twice); err != nil {
				f.t.Errorf("CreateRun: %v", err)
			}
		})
	}
	wg.Wait()
	if f.t.Failed() {
		return
	}

	queued := 0
	for _, run := range runs {
		got := f.tests(run.ID)
		if got[0].Cached != got[1].Cached || got[0].State != got[1].State {
			f.t.Errorf("one run saw its key both ways: %+v", got)
		}
		if !got[0].Cached {
			queued += len(got)
		}
	}
	// Only the shards with something to run can be claimed.
	for range queued {
		f.finish(core.OutcomePassed)
	}
	f.noWork()

	f.create(0, []string{"TestA"})
	f.finish(core.OutcomeFailed)
	f.wantCached(f.createCached(0, []string{"TestA"}))
	f.finish(core.OutcomePassed)
	f.wantCached(f.createCached(0, []string{"TestA"}), "TestA")
}

func (f fixture) abort(id core.RunID) []core.TestStatus {
	f.t.Helper()
	aborter, ok := f.store.(core.Aborter)
	if !ok {
		f.t.Fatalf("%T is not a core.Aborter", f.store)
	}
	aborted, err := aborter.Abort(f.ctx, id)
	if err != nil {
		f.t.Fatalf("Abort: %v", err)
	}
	return aborted
}

func abort(f fixture) {
	run := f.create(5, []string{"TestDone", "TestHeld"}, []string{"TestRerun"}, []string{"TestWaiting"})
	other := f.create(5, []string{"TestOther"})

	shard, lease := f.claim("w1")
	done, held := shard.Tests[0].ID, shard.Tests[1].ID
	f.record(lease, done, core.OutcomePassed, core.ReceiptRecorded, core.StatePassed)
	rerun, rerunLease := f.claim("w2")
	f.record(rerunLease, rerun.Tests[0].ID, core.OutcomeFailed, core.ReceiptRecorded, core.StateQueued)

	got := f.abort(run.ID)
	f.wantStates(got, map[string]core.TestState{
		"TestHeld": core.StateTimedOut, "TestRerun": core.StateTimedOut, "TestWaiting": core.StateTimedOut,
	})
	workers := map[string]core.WorkerID{}
	for _, s := range got {
		if s.RunID != run.ID || s.ID == "" || s.Cached {
			f.t.Errorf("aborted test = %+v", s)
		}
		workers[s.Name] = s.Worker
	}
	if want := map[string]core.WorkerID{"TestHeld": "w1", "TestRerun": "w2", "TestWaiting": ""}; !maps.Equal(workers, want) {
		f.t.Errorf("workers of the aborted tests = %v, want %v", workers, want)
	}

	if _, err := f.store.Heartbeat(f.ctx, lease, ttl); !errors.Is(err, core.ErrLeaseLost) {
		f.t.Errorf("Heartbeat after abort = %v, want ErrLeaseLost", err)
	}
	f.record(lease, held, core.OutcomePassed, core.ReceiptStale, core.StateTimedOut)
	f.record(lease, done, core.OutcomeFailed, core.ReceiptDuplicate, core.StatePassed)
	f.record(rerunLease, rerun.Tests[0].ID, core.OutcomePassed, core.ReceiptDuplicate, core.StateTimedOut)
	if executions, err := f.store.Executions(f.ctx, held); err != nil || len(executions) != 0 {
		f.t.Errorf("Executions of an aborted test = %+v, %v, want none", executions, err)
	}

	// The other run is untouched, and nothing brings the aborted one back.
	next, nextLease := f.claim("w3")
	if next.RunID != other.ID {
		f.t.Fatalf("claimed %+v, want the other run", next)
	}
	f.noWork()
	f.wantStates(f.lapse(), map[string]core.TestState{"TestOther": core.StateQueued})
	f.record(nextLease, next.Tests[0].ID, core.OutcomePassed, core.ReceiptStale, core.StateQueued)
	f.finish(core.OutcomePassed)
	f.noWork()

	if again := f.abort(run.ID); len(again) != 0 {
		f.t.Errorf("second Abort = %+v, want nothing", again)
	}
	f.wantStates(f.tests(run.ID), map[string]core.TestState{
		"TestDone": core.StatePassed, "TestHeld": core.StateTimedOut,
		"TestRerun": core.StateTimedOut, "TestWaiting": core.StateTimedOut,
	})
}

func abortUnknown(f fixture) {
	f.create(0, []string{"TestA"})
	aborter, ok := f.store.(core.Aborter)
	if !ok {
		f.t.Fatalf("%T is not a core.Aborter", f.store)
	}
	for _, id := range []core.RunID{"999999", "not a run"} {
		if _, err := aborter.Abort(f.ctx, id); !errors.Is(err, core.ErrNotFound) {
			f.t.Errorf("Abort(%q) = %v, want ErrNotFound", id, err)
		}
	}
	f.claim("w1")
}

// A run is aborted while workers claim, report and lose leases. Whatever the
// order, every test ends final and every test Abort returned has no pass.
func abortConcurrent(f fixture) {
	const shards, workers = 40, 8
	batches := make([][]string, shards)
	for i := range batches {
		batches[i] = []string{"TestA", "TestB"}
	}
	run := f.create(5, batches...)
	aborter, ok := f.store.(core.Aborter)
	if !ok {
		f.t.Fatalf("%T is not a core.Aborter", f.store)
	}

	var (
		wg      sync.WaitGroup
		start   = make(chan struct{})
		once    sync.Once
		aborted []core.TestStatus
	)
	for range workers {
		wg.Go(func() {
			defer once.Do(func() { close(start) })
			for {
				shard, lease, err := f.store.Claim(f.ctx, "w", ttl)
				if errors.Is(err, core.ErrNoWork) {
					return
				}
				if err != nil {
					f.t.Errorf("Claim: %v", err)
					return
				}
				for _, t := range shard.Tests {
					result := core.Result{TestID: t.ID, Outcome: core.OutcomePassed}
					if _, err := f.store.Record(f.ctx, lease, []core.Result{result}); err != nil {
						f.t.Errorf("Record: %v", err)
						return
					}
					once.Do(func() { close(start) })
				}
			}
		})
	}
	wg.Go(func() {
		<-start
		var err error
		if aborted, err = aborter.Abort(f.ctx, run.ID); err != nil {
			f.t.Errorf("Abort: %v", err)
		}
	})
	wg.Go(func() {
		<-start
		f.clock.Advance(ttl)
		if _, err := f.store.ExpireLeases(f.ctx); err != nil {
			f.t.Errorf("ExpireLeases: %v", err)
		}
	})
	wg.Wait()

	timedOut := map[core.TestID]bool{}
	for _, s := range aborted {
		timedOut[s.ID] = true
	}
	for _, s := range f.tests(run.ID) {
		want := core.StatePassed
		if timedOut[s.ID] {
			want = core.StateTimedOut
		}
		executions, err := f.store.Executions(f.ctx, s.ID)
		if err != nil || s.State != want || (len(executions) == 1) == timedOut[s.ID] {
			f.t.Errorf("test %+v has %d executions, %v, want %s", s, len(executions), err, want)
		}
	}
	f.noWork()
}
