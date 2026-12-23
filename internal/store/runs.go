package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// CreateRun implements core.Runs. The run and its shards appear all at once.
func (s *Store) CreateRun(ctx context.Context, spec core.RunSpec) (core.Run, error) {
	run := core.Run{BinaryHash: spec.Binary.Hash, RerunBudget: spec.RerunBudget, Created: s.now()}
	err := inTx(ctx, s.pool, func(tx pgx.Tx) error {
		var runID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO runs (binary_path, binary_hash, rerun_budget, created, trace_parent)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id`,
			spec.Binary.Path, spec.Binary.Hash, spec.RerunBudget, run.Created,
			spec.TraceParent).Scan(&runID); err != nil {
			return err
		}
		run.ID = formatID[core.RunID](runID)

		var cached map[string]bool
		if spec.UseCache {
			var err error
			if cached, err = cachedKeys(ctx, tx, spec); err != nil {
				return err
			}
		}
		hit := func(t core.Test) bool { return cached[core.CacheKey(spec.Binary.Hash, t.Name, t.Env)] }

		for _, tests := range spec.Shards {
			if len(tests) == 0 {
				continue
			}
			var shardID int64
			// A shard with nothing to run is never claimed.
			claimable := slices.ContainsFunc(tests, func(t core.Test) bool { return !hit(t) })
			if err := tx.QueryRow(ctx, `INSERT INTO shards (run_id, claimable) VALUES ($1, $2) RETURNING id`,
				runID, claimable).Scan(&shardID); err != nil {
				return err
			}
			// A batch runs in order, so ids rise in the order of the tests.
			batch := &pgx.Batch{}
			for _, t := range tests {
				state, fromCache := core.StateQueued, hit(t)
				if fromCache {
					state = core.StatePassed
				}
				batch.Queue(`
					INSERT INTO tests (run_id, shard_id, name, timeout_ns, env, state, cached)
					VALUES ($1, $2, $3, $4, $5, $6, $7)`,
					runID, shardID, t.Name, t.Timeout, t.Env, state, fromCache)
			}
			if err := tx.SendBatch(ctx, batch).Close(); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return core.Run{}, fmt.Errorf("create run: %w", err)
	}
	return run, nil
}

// cachedKeys returns which of the run's tests have a cached pass. It reads them
// in one statement, so that a result recorded meanwhile is seen by all of the
// run's tests or by none.
func cachedKeys(ctx context.Context, tx pgx.Tx, spec core.RunSpec) (map[string]bool, error) {
	var keys []string
	for _, tests := range spec.Shards {
		for _, t := range tests {
			keys = append(keys, core.CacheKey(spec.Binary.Hash, t.Name, t.Env))
		}
	}
	rows, err := tx.Query(ctx, `SELECT key FROM result_cache WHERE key = ANY($1)`, keys)
	if err != nil {
		return nil, err
	}
	cached := map[string]bool{}
	var key string
	_, err = pgx.ForEachRow(rows, []any{&key}, func() error {
		cached[key] = true
		return nil
	})
	return cached, err
}

// Run implements core.Runs.
func (s *Store) Run(ctx context.Context, id core.RunID) (core.Run, error) {
	notFound := fmt.Errorf("run %q: %w", id, core.ErrNotFound)
	runID, ok := parseID(id)
	if !ok {
		return core.Run{}, notFound
	}
	run := core.Run{ID: id}
	err := s.pool.QueryRow(ctx, `SELECT binary_hash, rerun_budget, created FROM runs WHERE id = $1`, runID).
		Scan(&run.BinaryHash, &run.RerunBudget, &run.Created)
	if errors.Is(err, pgx.ErrNoRows) {
		return core.Run{}, notFound
	}
	if err != nil {
		return core.Run{}, fmt.Errorf("run %q: %w", id, err)
	}
	run.Created = run.Created.UTC()
	return run, nil
}

// Tests implements core.Runs.
func (s *Store) Tests(ctx context.Context, id core.RunID) ([]core.TestStatus, error) {
	// Runs are never deleted by the store, so the two reads cannot disagree.
	if _, err := s.Run(ctx, id); err != nil {
		return nil, err
	}
	runID, _ := parseID(id)
	rows, err := s.pool.Query(ctx,
		`SELECT id, run_id, name, state, worker, cached FROM tests WHERE run_id = $1 ORDER BY id`, runID)
	if err != nil {
		return nil, fmt.Errorf("tests of run %q: %w", id, err)
	}
	tests, err := pgx.CollectRows(rows, scanStatus)
	if err != nil {
		return nil, fmt.Errorf("tests of run %q: %w", id, err)
	}
	return tests, nil
}

// scanStatus reads the columns id, run_id, name, state, worker and cached.
func scanStatus(row pgx.CollectableRow) (core.TestStatus, error) {
	var (
		status    core.TestStatus
		id, runID int64
	)
	err := row.Scan(&id, &runID, &status.Name, &status.State, &status.Worker, &status.Cached)
	status.ID = formatID[core.TestID](id)
	status.RunID = formatID[core.RunID](runID)
	return status, err
}

// Executions implements core.Runs.
func (s *Store) Executions(ctx context.Context, id core.TestID) ([]core.Execution, error) {
	notFound := fmt.Errorf("test %q: %w", id, core.ErrNotFound)
	testID, ok := parseID(id)
	if !ok {
		return nil, notFound
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tests WHERE id = $1)`, testID).
		Scan(&exists); err != nil {
		return nil, fmt.Errorf("test %q: %w", id, err)
	}
	if !exists {
		return nil, notFound
	}
	rows, err := s.pool.Query(ctx, `
		SELECT outcome, duration_ns, output, worker, attempt, recorded_at
		FROM executions WHERE test_id = $1 ORDER BY id`, testID)
	if err != nil {
		return nil, fmt.Errorf("executions of test %q: %w", id, err)
	}
	executions, err := pgx.AppendRows([]core.Execution(nil), rows,
		func(row pgx.CollectableRow) (core.Execution, error) {
			e := core.Execution{Result: core.Result{TestID: id}}
			err := row.Scan(&e.Outcome, &e.Duration, &e.Output, &e.Worker, &e.Attempt, &e.RecordedAt)
			e.RecordedAt = e.RecordedAt.UTC()
			return e, err
		})
	if err != nil {
		return nil, fmt.Errorf("executions of test %q: %w", id, err)
	}
	return executions, nil
}

// History implements core.Runs.
func (s *Store) History(ctx context.Context, binaryHash, testName string) ([]core.Outcome, error) {
	history, err := outcomes(ctx, s.pool,
		`SELECT outcome FROM executions WHERE binary_hash = $1 AND test_name = $2 ORDER BY id`,
		binaryHash, testName)
	if err != nil {
		return nil, fmt.Errorf("history of %q: %w", testName, err)
	}
	return history, nil
}

// Durations implements core.Runs.
func (s *Store) Durations(ctx context.Context, binaryHash string) (map[string]time.Duration, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (test_name) test_name, duration_ns FROM executions
		WHERE binary_hash = $1
		ORDER BY test_name, id DESC`, binaryHash)
	if err != nil {
		return nil, fmt.Errorf("durations: %w", err)
	}
	durations := map[string]time.Duration{}
	var (
		name string
		took time.Duration
	)
	if _, err := pgx.ForEachRow(rows, []any{&name, &took}, func() error {
		durations[name] = took
		return nil
	}); err != nil {
		return nil, fmt.Errorf("durations: %w", err)
	}
	return durations, nil
}
