package main

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// crashRow is what one repetition saw.
type crashRow struct {
	Runs     int `json:"runs"`
	Tests    int `json:"tests"`
	Workers  int `json:"workers"`
	Parallel int `json:"parallel"`
	Kills    int `json:"kills"`
	// KillsMidRun counts the kills of a worker that held unfinished tests, and
	// Stranded counts those tests.
	KillsMidRun int `json:"kills_mid_run"`
	Stranded    int `json:"stranded_tests"`
	// Lost counts tests with no recorded result at the end, and NotPassed those
	// that ended in another state: every test of this suite passes if it can run.
	Lost               int `json:"lost_results"`
	NotPassed          int `json:"not_passed"`
	RecordedMoreThanOn int `json:"recorded_more_than_once"`
	// Started and Finished count executions as the tests themselves noted them.
	Started  int `json:"executions_started"`
	Finished int `json:"executions_finished"`
	// Duplicates are the executions beyond one for each test.
	Duplicates int `json:"duplicate_executions"`
	// Recovery is the time from a kill until a stranded test's result was
	// recorded by another worker.
	RecoveryP50S float64 `json:"recovery_p50_s"`
	RecoveryP99S float64 `json:"recovery_p99_s"`
	RecoveryMaxS float64 `json:"recovery_max_s"`
	TotalS       float64 `json:"total_s"`
}

type crashes struct {
	// bin holds coordinator, worker and crash.test.
	bin      string
	database string
	runs     int
	workers  int
	parallel int
	// A worker is killed at a random time between killMin and killMax after the
	// one before it.
	killMin, killMax time.Duration
	seed             uint64
	reps             int
}

// benchCrash submits many runs to one fleet and kills workers while it works.
func benchCrash(ctx context.Context, cfg crashes, out io.Writer) (report, error) {
	var rows []crashRow
	for rep := range cfg.reps {
		row, err := crashOnce(ctx, cfg, cfg.seed+uint64(rep), out)
		if err != nil {
			return report{}, err
		}
		rows = append(rows, row)
		if _, err := fmt.Fprintf(out, "%d runs, %d kills: %d lost, %d not passed, %d duplicate executions, "+
			"recovery p50 %.2f s, p99 %.2f s\n", row.Runs, row.Kills, row.Lost, row.NotPassed, row.Duplicates,
			row.RecoveryP50S, row.RecoveryP99S); err != nil {
			return report{}, err
		}
	}
	return report{
		Experiment:  "crash",
		Repetitions: cfg.reps,
		Notes: []string{
			"A real coordinator and workers on one machine with PostgreSQL. All runs of 20 tests, each 500 ms, " +
				"are submitted first. Workers are then killed with SIGKILL at random and replaced until all are done.",
			"Leases last 15 s, with a heartbeat every 5 s. The coordinator was never killed.",
			"A test may execute more than once; its result is recorded once.",
		},
		Results: rows,
	}, nil
}

// kill is one killed worker and the tests it had not finished.
type kill struct {
	at       time.Time
	worker   string
	stranded []int64
}

func crashOnce(ctx context.Context, cfg crashes, seed uint64, out io.Writer) (row crashRow, err error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	database, drop, err := newSchema(ctx, cfg.database)
	if err != nil {
		return row, err
	}
	defer func() {
		if dropErr := drop(); err == nil {
			err = dropErr
		}
	}()
	log, err := os.CreateTemp("", "flakefleet-crash-*.log")
	if err != nil {
		return row, err
	}
	defer func() { _ = os.Remove(log.Name()) }()
	if err := log.Close(); err != nil {
		return row, err
	}

	procs := processes{bin: cfg.bin, database: database, env: []string{"FLAKEFLEET_BENCH_LOG=" + log.Name()}}
	defer procs.stop()
	grpcAddr, httpAddr, err := procs.coordinator(ctx, "crash")
	if err != nil {
		return row, err
	}
	db, err := pgx.Connect(ctx, database)
	if err != nil {
		return row, err
	}
	defer func() { _ = db.Close(context.WithoutCancel(ctx)) }()

	clock := core.SystemClock{}
	began := clock.Now()
	c := client{base: "http://" + httpAddr, clock: clock}
	for range cfg.runs {
		if _, err := c.call(ctx, http.MethodPost, "/api/runs", `{"suite":"crash"}`); err != nil {
			return row, err
		}
	}

	// Every worker gets a name of its own, so that the tests it held can be told
	// from those of its replacement.
	type live struct {
		id  string
		cmd *exec.Cmd
	}
	started := 0
	spawn := func() (live, error) {
		started++
		id := fmt.Sprintf("w%d", started)
		cmd, err := procs.worker(ctx, grpcAddr, id, cfg.parallel)
		return live{id: id, cmd: cmd}, err
	}
	workers := make([]live, cfg.workers)
	for i := range workers {
		if workers[i], err = spawn(); err != nil {
			return row, err
		}
	}

	random := rand.New(rand.NewPCG(seed, seed))
	wait := func() <-chan time.Time {
		return clock.After(cfg.killMin + time.Duration(random.Int64N(int64(cfg.killMax-cfg.killMin)+1)))
	}
	var kills []kill
	next, look := wait(), clock.After(time.Second)
	for done := false; !done; {
		select {
		case <-ctx.Done():
			return row, fmt.Errorf("the runs did not finish: %w", ctx.Err())
		case <-next:
			i := random.IntN(len(workers))
			victim := workers[i]
			if err := victim.cmd.Process.Kill(); err != nil {
				return row, fmt.Errorf("kill %s: %w", victim.id, err)
			}
			k := kill{at: clock.Now(), worker: victim.id}
			_ = victim.cmd.Wait()
			rows, err := db.Query(ctx, `SELECT id FROM tests WHERE worker = $1 AND state = 'LEASED'`, victim.id)
			if err != nil {
				return row, err
			}
			if k.stranded, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
				return row, err
			}
			kills = append(kills, k)
			if workers[i], err = spawn(); err != nil {
				return row, err
			}
			next = wait()
		case <-look:
			var left int
			if err := db.QueryRow(ctx, `SELECT count(*) FROM tests WHERE state IN ('QUEUED', 'LEASED')`).
				Scan(&left); err != nil {
				return row, err
			}
			done = left == 0
			if _, err := fmt.Fprintf(out, "%6.0f s: %d tests left, %d kills\n",
				clock.Now().Sub(began).Seconds(), left, len(kills)); err != nil {
				return row, err
			}
			look = clock.After(10 * time.Second)
		}
	}
	row.TotalS = seconds(clock.Now().Sub(began))
	// Orphaned tests of killed workers may still be about to note their end.
	select {
	case <-clock.After(2 * time.Second):
	case <-ctx.Done():
		return row, ctx.Err()
	}

	row.Runs, row.Workers, row.Parallel, row.Kills = cfg.runs, cfg.workers, cfg.parallel, len(kills)
	if err := db.QueryRow(ctx, `
		SELECT count(*),
			count(*) FILTER (WHERE n = 0),
			count(*) FILTER (WHERE state <> 'PASSED'),
			count(*) FILTER (WHERE n > 1)
		FROM (SELECT state, (SELECT count(*) FROM executions e WHERE e.test_id = t.id) AS n FROM tests t) AS each`).
		Scan(&row.Tests, &row.Lost, &row.NotPassed, &row.RecordedMoreThanOn); err != nil {
		return row, err
	}
	marks, err := os.ReadFile(log.Name())
	if err != nil {
		return row, err
	}
	row.Started, row.Finished = strings.Count(string(marks), "s"), strings.Count(string(marks), "e")
	row.Duplicates = row.Started - row.Tests

	var recovery []time.Duration
	for _, k := range kills {
		if len(k.stranded) == 0 {
			continue
		}
		row.KillsMidRun++
		row.Stranded += len(k.stranded)
		rows, err := db.Query(ctx, `
			SELECT recorded_at FROM executions WHERE test_id = ANY($1) AND worker <> $2`, k.stranded, k.worker)
		if err != nil {
			return row, err
		}
		recorded, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
		if err != nil {
			return row, err
		}
		for _, at := range recorded {
			recovery = append(recovery, at.Sub(k.at))
		}
	}
	if len(recovery) > 0 {
		slices.Sort(recovery)
		row.RecoveryP50S = seconds(percentile(recovery, 50))
		row.RecoveryP99S = seconds(percentile(recovery, 99))
		row.RecoveryMaxS = seconds(recovery[len(recovery)-1])
	}
	return row, nil
}
