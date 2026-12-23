package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/store"
)

// testsPerShard matches the shards that the API makes.
const testsPerShard = 10

// queueRow is what was measured with one number of claimers.
type queueRow struct {
	Claimers int `json:"claimers"`
	// Claims counts the successful claims over all repetitions, which the
	// percentiles are taken over.
	Claims int     `json:"claims"`
	P50MS  float64 `json:"p50_ms"`
	P99MS  float64 `json:"p99_ms"`
	// The lowest and highest p99 of a single repetition show how steady it is.
	P99MinMS        float64 `json:"p99_min_ms"`
	P99MaxMS        float64 `json:"p99_max_ms"`
	ClaimsPerSecond float64 `json:"claims_per_second"`
}

// benchQueue times Store.Claim while several claimers empty one queue.
func benchQueue(ctx context.Context, url string, levels []int, shards, reps int, out io.Writer) (report, error) {
	var rows []queueRow
	var server string
	if _, err := fmt.Fprintf(out, "%8s %8s %9s %9s %10s\n", "claimers", "claims", "p50 ms", "p99 ms", "claims/s"); err != nil {
		return report{}, err
	}
	for _, claimers := range levels {
		var all, p99s []time.Duration
		var busy time.Duration
		for range reps {
			took, elapsed, version, err := claimAll(ctx, url, claimers, shards)
			if err != nil {
				return report{}, fmt.Errorf("%d claimers: %w", claimers, err)
			}
			slices.Sort(took)
			all = append(all, took...)
			p99s = append(p99s, percentile(took, 99))
			busy += elapsed
			server = version
		}
		slices.Sort(all)
		row := queueRow{
			Claimers: claimers, Claims: len(all),
			P50MS: ms(percentile(all, 50)), P99MS: ms(percentile(all, 99)),
			P99MinMS: ms(slices.Min(p99s)), P99MaxMS: ms(slices.Max(p99s)),
			ClaimsPerSecond: float64(int(float64(len(all)) / busy.Seconds())),
		}
		rows = append(rows, row)
		if _, err := fmt.Fprintf(out, "%8d %8d %9.3f %9.3f %10.0f\n",
			row.Claimers, row.Claims, row.P50MS, row.P99MS, row.ClaimsPerSecond); err != nil {
			return report{}, err
		}
	}
	return report{
		Experiment:  "queue",
		Repetitions: reps,
		Notes: []string{
			fmt.Sprintf("Latency of Store.Claim, one transaction that leases a shard of %d tests, "+
				"with %d shards queued at the start of each repetition.", testsPerShard, shards),
			"Claimers call the store directly, so gRPC is not included. Each has its own connection, opened beforehand.",
			"Every repetition uses a new schema, analyzed after it is filled. PostgreSQL " + server + ".",
		},
		Results: rows,
	}, nil
}

// claimAll fills a new queue with shards and has claimers empty it. It returns
// how long each claim took, how long emptying took, and the server's version.
func claimAll(ctx context.Context, url string, claimers, shards int) (
	took []time.Duration, elapsed time.Duration, version string, err error,
) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		// The error would repeat the URL, which may hold a password.
		return nil, 0, "", errors.New("the database URL cannot be read")
	}
	schema := "bench_" + strings.ToLower(rand.Text())
	config.ConnConfig.RuntimeParams["search_path"] = schema
	config.MaxConns = int32(min(claimers, 1000)) + 1
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, 0, "", err
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		return nil, 0, "", err
	}
	defer func() {
		// Also after an interrupt, so that nothing is left behind.
		drop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, dropErr := pool.Exec(drop, "DROP SCHEMA "+schema+" CASCADE")
		err = errors.Join(err, dropErr)
	}()

	if err := store.Migrate(ctx, pool); err != nil {
		return nil, 0, "", err
	}
	s := store.New(pool, core.SystemClock{}, core.DetectorFunc(
		func(current, _ []core.Outcome, budget int) core.TestState { return core.Decide(current, budget) }))
	spec := core.RunSpec{Binary: core.Binary{Path: "bench.test", Hash: "bench"}}
	batch := make([]core.Test, testsPerShard)
	for i := range batch {
		batch[i] = core.Test{Name: fmt.Sprintf("Test%d", i), Timeout: time.Second}
	}
	for range shards {
		spec.Shards = append(spec.Shards, batch)
	}
	if _, err := s.CreateRun(ctx, spec); err != nil {
		return nil, 0, "", err
	}
	if _, err := pool.Exec(ctx, "ANALYZE"); err != nil {
		return nil, 0, "", err
	}
	if err := pool.QueryRow(ctx, "SHOW server_version").Scan(&version); err != nil {
		return nil, 0, "", err
	}
	if err := openConnections(ctx, pool, claimers); err != nil {
		return nil, 0, "", err
	}

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		claimed = map[core.ShardID]bool{}
		failure error
		start   = make(chan struct{})
	)
	for i := range claimers {
		wg.Go(func() {
			<-start
			for {
				before := time.Now()
				shard, _, err := s.Claim(ctx, core.WorkerID(fmt.Sprintf("w%d", i)), time.Hour)
				latency := time.Since(before)
				if errors.Is(err, core.ErrNoWork) {
					return
				}
				mu.Lock()
				switch {
				case err != nil:
					failure = err
				case claimed[shard.ID]:
					failure = fmt.Errorf("shard %s was claimed twice", shard.ID)
				default:
					claimed[shard.ID] = true
					took = append(took, latency)
				}
				stop := failure != nil
				mu.Unlock()
				if stop {
					return
				}
			}
		})
	}
	began := time.Now()
	close(start)
	wg.Wait()
	elapsed = time.Since(began)
	if failure == nil && len(claimed) != shards {
		failure = fmt.Errorf("claimed %d of %d shards", len(claimed), shards)
	}
	return took, elapsed, version, failure
}

// openConnections makes the pool connect n times, so that no claim pays for it.
func openConnections(ctx context.Context, pool *pgxpool.Pool, n int) error {
	held := make([]*pgxpool.Conn, 0, n)
	defer func() {
		for _, c := range held {
			c.Release()
		}
	}()
	for range n {
		c, err := pool.Acquire(ctx)
		if err != nil {
			return err
		}
		held = append(held, c)
		if _, err := c.Exec(ctx, "SELECT 1", pgx.QueryExecModeSimpleProtocol); err != nil {
			return err
		}
	}
	return nil
}
