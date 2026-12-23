package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// Every change to a shard or its tests is made while holding the lock on the
// shard's row, which puts Claim, Heartbeat, Record, ExpireLeases and Abort of
// one shard in a single order.

// Claim implements core.Queue.
func (s *Store) Claim(ctx context.Context, worker core.WorkerID, ttl time.Duration) (core.Shard, core.Lease, error) {
	var (
		shard core.Shard
		lease core.Lease
	)
	err := inTx(ctx, s.pool, func(tx pgx.Tx) error {
		// SKIP LOCKED sends concurrent claimers to different shards.
		var shardID, runID int64
		err := tx.QueryRow(ctx, `
			SELECT id, run_id FROM shards
			WHERE claimable
			ORDER BY id
			LIMIT 1
			FOR UPDATE SKIP LOCKED`).Scan(&shardID, &runID)
		if errors.Is(err, pgx.ErrNoRows) {
			return core.ErrNoWork
		}
		if err != nil {
			return err
		}

		shard = core.Shard{ID: formatID[core.ShardID](shardID), RunID: formatID[core.RunID](runID)}
		lease = core.Lease{ShardID: shard.ID, Worker: worker, Expires: dbTime(s.clock.Now().Add(ttl))}
		if err := tx.QueryRow(ctx, `
			UPDATE shards SET attempt = attempt + 1, held = true, claimable = false, expires = $2
			WHERE id = $1
			RETURNING attempt`, shardID, lease.Expires).Scan(&lease.Attempt); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT binary_path, binary_hash, trace_parent FROM runs WHERE id = $1`, runID).
			Scan(&shard.Binary.Path, &shard.Binary.Hash, &shard.TraceParent); err != nil {
			return err
		}

		rows, err := tx.Query(ctx, `
			UPDATE tests SET state = $2, worker = $3
			WHERE shard_id = $1 AND state = $4
			RETURNING id, name, timeout_ns, env`,
			shardID, core.StateLeased, worker, core.StateQueued)
		if err != nil {
			return err
		}
		shard.Tests, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Test, error) {
			var (
				test core.Test
				id   int64
			)
			err := row.Scan(&id, &test.Name, &test.Timeout, &test.Env)
			test.ID = formatID[core.TestID](id)
			return test, err
		})
		// RETURNING has no order. Ids rise in the order the tests were given.
		slices.SortFunc(shard.Tests, func(a, b core.Test) int {
			x, _ := parseID(a.ID)
			y, _ := parseID(b.ID)
			return cmp.Compare(x, y)
		})
		return err
	})
	if err != nil {
		return core.Shard{}, core.Lease{}, fmt.Errorf("claim: %w", err)
	}
	return shard, lease, nil
}

// Heartbeat implements core.Queue.
func (s *Store) Heartbeat(ctx context.Context, lease core.Lease, ttl time.Duration) (core.Lease, error) {
	shardID, ok := parseID(lease.ShardID)
	if !ok {
		return core.Lease{}, core.ErrLeaseLost
	}
	expires := dbTime(s.clock.Now().Add(ttl))
	// One statement: PostgreSQL rechecks the condition after waiting for the row.
	tag, err := s.pool.Exec(ctx,
		`UPDATE shards SET expires = $3 WHERE id = $1 AND attempt = $2 AND held`,
		shardID, lease.Attempt, expires)
	if err != nil {
		return core.Lease{}, fmt.Errorf("heartbeat: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return core.Lease{}, core.ErrLeaseLost
	}
	lease.Expires = expires
	return lease, nil
}

// leasedShard is a shard whose row Record has locked, with its tests.
type leasedShard struct {
	id, runID  int64
	binaryHash string
	budget     int
	// holds says that the caller's lease is the one in force.
	holds bool
	tests map[core.TestID]*shardTest
}

type shardTest struct {
	id    int64
	name  string
	env   map[string]string
	state core.TestState
}

func (sh *leasedShard) hasTestIn(state core.TestState) bool {
	for _, t := range sh.tests {
		if t.state == state {
			return true
		}
	}
	return false
}

// Record implements core.Queue. All results of one call are stored together or
// not at all.
func (s *Store) Record(ctx context.Context, lease core.Lease, results []core.Result) ([]core.Recorded, error) {
	out := make([]core.Recorded, len(results))
	err := inTx(ctx, s.pool, func(tx pgx.Tx) error {
		sh, err := lockShard(ctx, tx, lease)
		if err != nil {
			return err
		}
		// Check every result before changing anything.
		for _, res := range results {
			if sh.tests[res.TestID] == nil {
				return fmt.Errorf("test %q in shard %q: %w", res.TestID, lease.ShardID, core.ErrNotFound)
			}
		}
		if sh.holds {
			if err := lockHistories(ctx, tx, sh, results); err != nil {
				return err
			}
		}

		recorded := false
		for i, res := range results {
			t := sh.tests[res.TestID]
			var duplicate bool
			if err := tx.QueryRow(ctx,
				`SELECT EXISTS (SELECT 1 FROM executions WHERE test_id = $1 AND attempt = $2)`,
				t.id, lease.Attempt).Scan(&duplicate); err != nil {
				return err
			}
			switch {
			case duplicate:
				out[i].Receipt = core.ReceiptDuplicate
			case !sh.holds || t.state != core.StateLeased:
				out[i].Receipt = core.ReceiptStale
			default:
				out[i].Receipt = core.ReceiptRecorded
				if err := s.record(ctx, tx, sh, t, lease, res); err != nil {
					return err
				}
				recorded = true
				// The lease ends with its last result.
				sh.holds = sh.hasTestIn(core.StateLeased)
			}
			out[i].RunID = formatID[core.RunID](sh.runID)
			out[i].State = t.state
		}

		if recorded && !sh.holds {
			_, err = tx.Exec(ctx, `UPDATE shards SET held = false, claimable = $2 WHERE id = $1`,
				sh.id, sh.hasTestIn(core.StateQueued))
			return err
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("record: %w", err)
	}
	return out, nil
}

func lockShard(ctx context.Context, tx pgx.Tx, lease core.Lease) (*leasedShard, error) {
	notFound := fmt.Errorf("shard %q: %w", lease.ShardID, core.ErrNotFound)
	id, ok := parseID(lease.ShardID)
	if !ok {
		return nil, notFound
	}
	sh := &leasedShard{id: id, tests: map[core.TestID]*shardTest{}}
	var (
		attempt int64
		held    bool
	)
	err := tx.QueryRow(ctx,
		`SELECT run_id, attempt, held FROM shards WHERE id = $1 FOR UPDATE`, id).
		Scan(&sh.runID, &attempt, &held)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound
	}
	if err != nil {
		return nil, err
	}
	sh.holds = held && attempt == lease.Attempt
	if err := tx.QueryRow(ctx, `SELECT binary_hash, rerun_budget FROM runs WHERE id = $1`, sh.runID).
		Scan(&sh.binaryHash, &sh.budget); err != nil {
		return nil, err
	}

	rows, err := tx.Query(ctx, `SELECT id, name, env, state FROM tests WHERE shard_id = $1`, id)
	if err != nil {
		return nil, err
	}
	var t shardTest
	_, err = pgx.ForEachRow(rows, []any{&t.id, &t.name, &t.env, &t.state}, func() error {
		row := t
		// Scanning into a map that is already there would add to it.
		t.env = nil
		sh.tests[formatID[core.TestID](row.id)] = &row
		return nil
	})
	return sh, err
}

// lockHistories makes calls that record the same test name at the same binary
// hash, in different runs, take turns until they commit. Without it two of them
// could each decide without seeing the other's outcome. The locks are taken in
// key order so that two calls cannot deadlock.
func lockHistories(ctx context.Context, tx pgx.Tx, sh *leasedShard, results []core.Result) error {
	keys := make([]int32, 0, len(results))
	for _, res := range results {
		h := fnv.New32a()
		// The NUL keeps the two parts apart. A collision only costs a wait.
		h.Write([]byte(sh.binaryHash + "\x00" + sh.tests[res.TestID].name))
		keys = append(keys, int32(h.Sum32()))
	}
	slices.Sort(keys)
	for _, key := range slices.Compact(keys) {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int, $2::int)`, lockHistory, key); err != nil {
			return err
		}
	}
	return nil
}

// record stores one execution and moves the test to the state it leads to.
func (s *Store) record(
	ctx context.Context, tx pgx.Tx, sh *leasedShard, t *shardTest, lease core.Lease, res core.Result,
) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO executions
			(test_id, run_id, binary_hash, test_name, attempt, worker, outcome, duration_ns, output, recorded_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		t.id, sh.runID, sh.binaryHash, t.name, lease.Attempt, lease.Worker,
		res.Outcome, res.Duration, res.Output, s.now()); err != nil {
		return err
	}
	current, err := outcomes(ctx, tx, `SELECT outcome FROM executions WHERE test_id = $1 ORDER BY id`, t.id)
	if err != nil {
		return err
	}
	prior, err := outcomes(ctx, tx, `
		SELECT outcome FROM executions
		WHERE binary_hash = $1 AND test_name = $2 AND run_id <> $3
		ORDER BY id`, sh.binaryHash, t.name, sh.runID)
	if err != nil {
		return err
	}
	t.state = s.detector.Decide(current, prior, sh.budget)
	if _, err := tx.Exec(ctx, `UPDATE tests SET state = $2 WHERE id = $1`, t.id, t.state); err != nil {
		return err
	}
	return updateCache(ctx, tx, core.CacheKey(sh.binaryHash, t.name, t.env), res.Outcome, current, t.state)
}

// updateCache applies one recorded execution to the cache. The caller holds the
// history lock of the test, so calls for one key take effect in commit order.
func updateCache(
	ctx context.Context, tx pgx.Tx, key string, outcome core.Outcome, current []core.Outcome, state core.TestState,
) error {
	failed := func(o core.Outcome) bool { return o != core.OutcomePassed }
	var err error
	switch {
	case failed(outcome):
		_, err = tx.Exec(ctx, `DELETE FROM result_cache WHERE key = $1`, key)
	case state == core.StatePassed && !slices.ContainsFunc(current, failed):
		_, err = tx.Exec(ctx, `INSERT INTO result_cache (key) VALUES ($1) ON CONFLICT DO NOTHING`, key)
	}
	return err
}

// querier is what a pool and a transaction share.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func outcomes(ctx context.Context, q querier, sql string, args ...any) ([]core.Outcome, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	// AppendRows leaves the slice nil when there is nothing, like an empty history.
	return pgx.AppendRows([]core.Outcome(nil), rows, pgx.RowTo[core.Outcome])
}

// ExpireLeases implements core.Queue.
func (s *Store) ExpireLeases(ctx context.Context) ([]core.TestStatus, error) {
	var moved []core.TestStatus
	err := inTx(ctx, s.pool, func(tx pgx.Tx) error {
		// Locking in id order keeps two callers from deadlocking. After a wait,
		// a shard whose lease was renewed or ended meanwhile is left out.
		rows, err := tx.Query(ctx, `
			SELECT id FROM shards
			WHERE held AND expires <= $1
			ORDER BY id
			FOR UPDATE`, s.now())
		if err != nil {
			return err
		}
		expired, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil || len(expired) == 0 {
			return err
		}

		if _, err := tx.Exec(ctx,
			`UPDATE shards SET held = false, expiries = expiries + 1 WHERE id = ANY($1)`, expired); err != nil {
			return err
		}
		// Only a LEASED test is without a result: one that is QUEUED for a rerun
		// has reported, and stays queued even when its shard is given up.
		rows, err = tx.Query(ctx, `
			WITH moved AS (
				UPDATE tests SET state = CASE WHEN shards.expiries >= $2 THEN $3 ELSE $4 END
				FROM shards
				WHERE shards.id = tests.shard_id AND tests.shard_id = ANY($1) AND tests.state = $5
				RETURNING tests.id, tests.shard_id, tests.run_id, tests.name, tests.state, tests.worker, tests.cached
			)
			SELECT id, run_id, name, state, worker, cached FROM moved ORDER BY shard_id, id`,
			expired, core.MaxExpiries, core.StateFailed, core.StateQueued, core.StateLeased)
		if err != nil {
			return err
		}
		moved, err = pgx.AppendRows(moved, rows, scanStatus)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE shards SET claimable = EXISTS (
				SELECT 1 FROM tests WHERE tests.shard_id = shards.id AND tests.state = $2)
			WHERE id = ANY($1)`, expired, core.StateQueued)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("expire leases: %w", err)
	}
	return moved, nil
}

// Abort implements core.Aborter.
func (s *Store) Abort(ctx context.Context, id core.RunID) ([]core.TestStatus, error) {
	// A run and its shards appear together and are never deleted by the store.
	if _, err := s.Run(ctx, id); err != nil {
		return nil, err
	}
	runID, _ := parseID(id)
	var aborted []core.TestStatus
	err := inTx(ctx, s.pool, func(tx pgx.Tx) error {
		// In id order, as ExpireLeases locks them, so the two cannot deadlock.
		if _, err := tx.Exec(ctx, `SELECT id FROM shards WHERE run_id = $1 ORDER BY id FOR UPDATE`, runID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`UPDATE shards SET held = false, claimable = false WHERE run_id = $1`, runID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			WITH aborted AS (
				UPDATE tests SET state = $2
				WHERE run_id = $1 AND state IN ($3, $4)
				RETURNING id, shard_id, run_id, name, state, worker, cached
			)
			SELECT id, run_id, name, state, worker, cached FROM aborted ORDER BY shard_id, id`,
			runID, core.StateTimedOut, core.StateQueued, core.StateLeased)
		if err != nil {
			return err
		}
		aborted, err = pgx.AppendRows([]core.TestStatus(nil), rows, scanStatus)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("abort run %q: %w", id, err)
	}
	return aborted, nil
}
