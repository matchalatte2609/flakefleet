package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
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
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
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
	// cache makes every run ask for the result cache.
	cache bool
	// anyState accepts tests that did not pass. Without it they are an error,
	// since reruns would make the time mean something else.
	anyState bool
}

// timed is what timeRun saw. The names are in the order of the run's shards.
type timed struct {
	took, warmUpTook   time.Duration
	names, warmUpNames []string
	// run is the timed run as it ended.
	run httpapi.Run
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

	procs := processes{bin: cfg.bin, database: database}
	defer procs.stop()
	grpcAddr, httpAddr, err := procs.coordinator(ctx, cfg.suite, cfg.coordinatorArgs...)
	if err != nil {
		return timed{}, err
	}

	for i := range cfg.workers {
		if _, err := procs.worker(ctx, grpcAddr, fmt.Sprintf("w%d", i+1), cfg.parallel); err != nil {
			return timed{}, err
		}
	}
	clock := core.SystemClock{}
	// Lets every worker connect and start asking.
	select {
	case <-clock.After(time.Second):
	case <-ctx.Done():
		return timed{}, ctx.Err()
	}

	c := client{base: "http://" + httpAddr, clock: clock, poll: scalingPoll, cache: cfg.cache}
	if cfg.warmUp {
		took, run, err := c.timeSuite(ctx, cfg)
		if err != nil {
			return timed{}, fmt.Errorf("warm-up: %w", err)
		}
		out.warmUpTook, out.warmUpNames = took, names(run)
	}
	out.took, out.run, err = c.timeSuite(ctx, cfg)
	out.names = names(out.run)
	return out, err
}

func names(run httpapi.Run) []string {
	out := make([]string, len(run.Tests))
	for i, t := range run.Tests {
		out[i] = t.Name
	}
	return out
}

// timeSuite submits a run and waits for it. It returns how long that took and
// the run as it ended.
func (c client) timeSuite(ctx context.Context, cfg fleet) (time.Duration, httpapi.Run, error) {
	body, err := json.Marshal(httpapi.CreateRunRequest{Suite: cfg.suite, Cache: c.cache})
	if err != nil {
		return 0, httpapi.Run{}, err
	}
	began := c.clock.Now()
	run, err := c.call(ctx, http.MethodPost, "/api/runs", string(body))
	if err != nil {
		return 0, run, err
	}
	for !run.Done {
		select {
		case <-c.clock.After(c.poll):
		case <-ctx.Done():
			return 0, run, fmt.Errorf("run not finished: %w", ctx.Err())
		}
		if run, err = c.call(ctx, http.MethodGet, "/api/runs/"+string(run.ID), ""); err != nil {
			return 0, run, err
		}
	}
	took := c.clock.Now().Sub(began)
	for _, t := range run.Tests {
		if !cfg.anyState && t.State != core.StatePassed {
			return 0, run, fmt.Errorf("%s ended %s", t.Name, t.State)
		}
	}
	return took, run, nil
}

// processes are the coordinator and workers that an experiment started.
type processes struct {
	// bin holds coordinator, worker and the test binaries.
	bin, database string
	// env is added to the environment of every process.
	env     []string
	running []*exec.Cmd
}

// start runs a program and returns it with what it logs, which the caller must
// keep reading: a full pipe would stop the program.
func (p *processes) start(ctx context.Context, name string, args ...string) (*exec.Cmd, io.Reader, error) {
	cmd := exec.CommandContext(ctx, filepath.Join(p.bin, name), args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGINT) }
	cmd.WaitDelay = 10 * time.Second
	cmd.Env = append(os.Environ(), "FLAKEFLEET_DATABASE_URL="+p.database)
	cmd.Env = append(cmd.Env, p.env...)
	logs, err := cmd.StderrPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	p.running = append(p.running, cmd)
	return cmd, logs, nil
}

// coordinator starts a coordinator of one suite and returns its addresses.
func (p *processes) coordinator(ctx context.Context, suite string, args ...string) (grpcAddr, httpAddr string, err error) {
	_, logs, err := p.start(ctx, "coordinator", append([]string{"-grpc", "127.0.0.1:0", "-http", "127.0.0.1:0",
		"-suite", suite + "=" + filepath.Join(p.bin, suite+".test")}, args...)...)
	if err != nil {
		return "", "", err
	}
	var last string
	lines := bufio.NewScanner(logs)
	for lines.Scan() {
		last = lines.Text()
		if m := listening.FindStringSubmatch(last); m != nil {
			go func() { _, _ = io.Copy(io.Discard, logs) }()
			return m[1], m[2], nil
		}
	}
	return "", "", fmt.Errorf("the coordinator did not start: %s", last)
}

func (p *processes) worker(ctx context.Context, grpcAddr, id string, parallel int) (*exec.Cmd, error) {
	cmd, logs, err := p.start(ctx, "worker", "-coordinator", grpcAddr, "-id", id, "-parallel", strconv.Itoa(parallel))
	if err != nil {
		return nil, err
	}
	go func() { _, _ = io.Copy(io.Discard, logs) }()
	return cmd, nil
}

// stop ends every process, the last started first. An interrupted worker kills
// the tests it is running. A process already waited for is left alone.
func (p *processes) stop() {
	for _, cmd := range slices.Backward(p.running) {
		if cmd.ProcessState != nil {
			continue
		}
		_ = cmd.Process.Signal(syscall.SIGINT)
		_ = cmd.Wait()
	}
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
