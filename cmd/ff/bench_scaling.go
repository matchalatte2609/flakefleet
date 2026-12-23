package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// scalingRow is what was measured for one suite with one number of workers.
type scalingRow struct {
	Suite   string `json:"suite"`
	Workers int    `json:"workers"`
	Tests   int    `json:"tests"`
	// Seconds from submitting a run until it was done, over the repetitions.
	MedianS float64 `json:"median_s"`
	MinS    float64 `json:"min_s"`
	MaxS    float64 `json:"max_s"`
	// Speedup is the median with the fewest workers divided by this median.
	Speedup float64 `json:"speedup"`
}

// scalingPoll is how often a run is looked at while it is timed.
const scalingPoll = 20 * time.Millisecond

type scaling struct {
	// bin holds coordinator, worker and a <suite>.test for each suite.
	bin      string
	database string
	suites   []string
	workers  []int
	reps     int
}

// benchScaling times runs of each suite with different numbers of workers, each
// of which runs one test at a time.
func benchScaling(ctx context.Context, cfg scaling, out io.Writer) (report, error) {
	took := map[string]map[int][]time.Duration{}
	tests := map[string]int{}
	// Repetitions are the outer loop, so that a machine that slows down over
	// time does not count against one number of workers.
	for rep := range cfg.reps {
		for _, suite := range cfg.suites {
			if took[suite] == nil {
				took[suite] = map[int][]time.Duration{}
			}
			for _, workers := range cfg.workers {
				run, err := timeRun(ctx, fleet{
					bin: cfg.bin, database: cfg.database, suite: suite, workers: workers, parallel: 1,
				})
				if err != nil {
					return report{}, fmt.Errorf("%s with %d workers: %w", suite, workers, err)
				}
				elapsed := run.took
				took[suite][workers] = append(took[suite][workers], elapsed)
				tests[suite] = len(run.names)
				if _, err := fmt.Fprintf(out, "rep %d: %-6s %2d workers %7.2f s\n",
					rep+1, suite, workers, elapsed.Seconds()); err != nil {
					return report{}, err
				}
			}
		}
	}

	var rows []scalingRow
	if _, err := fmt.Fprintf(out, "\n%-6s %7s %9s %8s\n", "suite", "workers", "median s", "speedup"); err != nil {
		return report{}, err
	}
	for _, suite := range cfg.suites {
		var base time.Duration
		for _, workers := range cfg.workers {
			all := took[suite][workers]
			slices.Sort(all)
			median := percentile(all, 50)
			if base == 0 {
				base = median
			}
			row := scalingRow{
				Suite: suite, Workers: workers, Tests: tests[suite],
				MedianS: seconds(median), MinS: seconds(all[0]), MaxS: seconds(all[len(all)-1]),
				Speedup: float64(int(float64(base)/float64(median)*100+0.5)) / 100,
			}
			rows = append(rows, row)
			if _, err := fmt.Fprintf(out, "%-6s %7d %9.2f %8.2f\n", suite, workers, row.MedianS, row.Speedup); err != nil {
				return report{}, err
			}
		}
	}
	return report{
		Experiment:  "scaling",
		Repetitions: cfg.reps,
		Notes: []string{
			"Time from submitting a run until it was done, with a real coordinator and worker processes " +
				"on one machine and PostgreSQL.",
			"Each worker runs one test at a time and takes a shard of 10 tests at once. An idle worker asks " +
				"for work every 500 ms, so a run can wait that long to start.",
			"sleep: tests that wait 200 ms. cpu: tests that each do a fixed amount of hashing, about 200 ms " +
				"when a core is free.",
		},
		Results: rows,
	}, nil
}

func seconds(d time.Duration) float64 { return float64(d.Milliseconds()) / 1000 }

var listening = regexp.MustCompile(`INFO listening grpc=(\S+) http=(\S+)`)

// fleet is the processes that one timed run is measured on.
type fleet struct {
	// bin holds coordinator, worker and <suite>.test.
	bin, database, suite string
	workers, parallel    int
	// coordinatorArgs are extra flags of the coordinator.
	coordinatorArgs []string
	// warmUp runs the suite once before the timed run, so that the coordinator
	// knows how long its tests take.
	warmUp bool
}

// timed is what timeRun saw. The names are in the order of the run's shards.
type timed struct {
	took              time.Duration
	names, warmUpName []string
}

// timeRun starts a coordinator on an empty schema and the workers, times one
// run, and stops them.
func timeRun(ctx context.Context, cfg fleet) (out timed, err error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	database, drop, err := newSchema(ctx, cfg.database)
	if err != nil {
		return timed{}, err
	}
	defer func() { err = errors.Join(err, drop()) }()

	var running []*exec.Cmd
	defer func() {
		for _, cmd := range slices.Backward(running) {
			// An interrupted worker kills the tests it is running.
			_ = cmd.Process.Signal(syscall.SIGINT)
			_ = cmd.Wait()
		}
	}()
	start := func(name string, args ...string) (io.Reader, error) {
		cmd := exec.CommandContext(ctx, filepath.Join(cfg.bin, name), args...)
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGINT) }
		cmd.WaitDelay = 10 * time.Second
		cmd.Env = append(os.Environ(), "FLAKEFLEET_DATABASE_URL="+database)
		logs, err := cmd.StderrPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		running = append(running, cmd)
		return logs, nil
	}

	logs, err := start("coordinator", append([]string{"-grpc", "127.0.0.1:0", "-http", "127.0.0.1:0",
		"-suite", cfg.suite + "=" + filepath.Join(cfg.bin, cfg.suite+".test")}, cfg.coordinatorArgs...)...)
	if err != nil {
		return timed{}, err
	}
	var grpcAddr, httpAddr, last string
	lines := bufio.NewScanner(logs)
	for grpcAddr == "" && lines.Scan() {
		last = lines.Text()
		if m := listening.FindStringSubmatch(last); m != nil {
			grpcAddr, httpAddr = m[1], m[2]
		}
	}
	if grpcAddr == "" {
		return timed{}, fmt.Errorf("the coordinator did not start: %s", last)
	}
	// A full pipe would stop the coordinator.
	go func() { _, _ = io.Copy(io.Discard, logs) }()

	for i := range cfg.workers {
		logs, err := start("worker", "-coordinator", grpcAddr, "-id", fmt.Sprintf("w%d", i+1),
			"-parallel", strconv.Itoa(cfg.parallel))
		if err != nil {
			return timed{}, err
		}
		go func() { _, _ = io.Copy(io.Discard, logs) }()
	}
	clock := core.SystemClock{}
	// Lets every worker connect and start asking.
	select {
	case <-clock.After(time.Second):
	case <-ctx.Done():
		return timed{}, ctx.Err()
	}

	c := client{base: "http://" + httpAddr, clock: clock, poll: scalingPoll}
	if cfg.warmUp {
		_, names, err := c.timeSuite(ctx, cfg.suite)
		if err != nil {
			return timed{}, fmt.Errorf("warm-up: %w", err)
		}
		out.warmUpName = names
	}
	out.took, out.names, err = c.timeSuite(ctx, cfg.suite)
	return out, err
}

// timeSuite submits a run and waits for it. It returns how long that took and
// the names of the tests in the run's order.
func (c client) timeSuite(ctx context.Context, suite string) (time.Duration, []string, error) {
	began := c.clock.Now()
	run, err := c.call(ctx, http.MethodPost, "/api/runs", fmt.Sprintf(`{"suite":%q}`, suite))
	if err != nil {
		return 0, nil, err
	}
	for !run.Done {
		select {
		case <-c.clock.After(c.poll):
		case <-ctx.Done():
			return 0, nil, fmt.Errorf("run not finished: %w", ctx.Err())
		}
		if run, err = c.call(ctx, http.MethodGet, "/api/runs/"+string(run.ID), ""); err != nil {
			return 0, nil, err
		}
	}
	took := c.clock.Now().Sub(began)
	// A failed test reruns, which would make the time mean something else.
	names := make([]string, len(run.Tests))
	for i, t := range run.Tests {
		if t.State != core.StatePassed {
			return 0, nil, fmt.Errorf("%s ended %s", t.Name, t.State)
		}
		names[i] = t.Name
	}
	return took, names, nil
}

// newSchema returns the database URL of a new empty schema, and a function that
// drops it.
func newSchema(ctx context.Context, database string) (string, func() error, error) {
	u, err := url.Parse(database)
	if err != nil || u.Scheme == "" {
		// The error would repeat the URL, which may hold a password.
		return "", nil, errors.New("the database must be given as a postgres:// URL")
	}
	schema := "bench_" + strings.ToLower(rand.Text())
	conn, err := pgx.Connect(ctx, database)
	if err != nil {
		return "", nil, err
	}
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		return "", nil, errors.Join(err, conn.Close(ctx))
	}
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	drop := func() error {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, err := conn.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		return errors.Join(err, conn.Close(ctx))
	}
	return u.String(), drop, nil
}
