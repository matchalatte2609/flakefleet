package store_test

import (
	"context"
	"testing"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/store"
)

func cachedSpec(env map[string]string) core.RunSpec {
	return core.RunSpec{
		Binary:   core.Binary{Path: "/suites/sample.test", Hash: "hash-1"},
		Shards:   [][]core.Test{{{Name: "TestA", Env: env}, {Name: "TestB"}}},
		UseCache: true,
	}
}

func passAll(t *testing.T, s *store.Store) {
	t.Helper()
	ctx := context.Background()
	shard, lease, err := s.Claim(ctx, "w1", ttl)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	var results []core.Result
	for _, test := range shard.Tests {
		results = append(results, core.Result{TestID: test.ID, Outcome: core.OutcomePassed})
	}
	if _, err := s.Record(ctx, lease, results); err != nil {
		t.Fatalf("Record: %v", err)
	}
}

func wantAllCached(t *testing.T, s *store.Store, spec core.RunSpec, want bool) {
	t.Helper()
	ctx := context.Background()
	run, err := s.CreateRun(ctx, spec)
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	tests, err := s.Tests(ctx, run.ID)
	if err != nil {
		t.Fatalf("Tests: %v", err)
	}
	for _, test := range tests {
		if test.Cached != want {
			t.Errorf("test = %+v, want cached %t", test, want)
		}
	}
}

// The key that a result is cached under is made from the environment as it is
// read back, which must give the key of the environment as it was given.
func TestCacheSurvivesRestart(t *testing.T) {
	db := newDatabase(t)
	before, pool := db.open(t, newClock(), rerunOnly)
	spec := cachedSpec(map[string]string{"B": "2", "A": "é \"quoted\" <&>"})
	wantAllCached(t, before, spec, false)
	passAll(t, before)
	pool.Close()

	after, _ := db.open(t, newClock(), rerunOnly)
	wantAllCached(t, after, spec, true)
}

// A database made before the cache has neither the column nor the table, and
// holds runs that must stay readable and runnable.
func TestMigrateAddsTheCache(t *testing.T) {
	ctx := context.Background()
	db := newDatabase(t)
	s, pool := db.open(t, newClock(), rerunOnly)
	run := createRun(t, s, 0, 1, 2)
	if _, err := pool.Exec(ctx, `
		ALTER TABLE tests DROP COLUMN cached;
		DROP TABLE result_cache;
		DROP INDEX shards_by_run`); err != nil {
		t.Fatalf("make the old schema: %v", err)
	}

	upgraded, _ := db.open(t, newClock(), rerunOnly)
	tests, err := upgraded.Tests(ctx, run.ID)
	if err != nil || len(tests) != 2 || tests[0].Cached || tests[0].State != core.StateQueued {
		t.Fatalf("Tests of an old run = %+v, %v", tests, err)
	}
	passAll(t, upgraded)
	spec := cachedSpec(nil)
	spec.Shards = [][]core.Test{{{Name: "Test0"}, {Name: "Test1"}}}
	wantAllCached(t, upgraded, spec, true)
}
