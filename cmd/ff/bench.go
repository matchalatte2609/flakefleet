package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// report is the results file of one experiment. It names the machine but not
// the host, which often holds its owner's name.
type report struct {
	Experiment  string    `json:"experiment"`
	Recorded    time.Time `json:"recorded"`
	Command     string    `json:"command"`
	Machine     machine   `json:"machine"`
	Repetitions int       `json:"repetitions"`
	// Notes says what was measured, for someone who reads only this file.
	Notes   []string `json:"notes"`
	Results any      `json:"results"`
}

type machine struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
	CPU  string `json:"cpu"`
	CPUs int    `json:"cpus"`
	Go   string `json:"go"`
}

func thisMachine(ctx context.Context) machine {
	return machine{
		OS: runtime.GOOS, Arch: runtime.GOARCH, CPU: cpuModel(ctx), CPUs: runtime.NumCPU(), Go: runtime.Version(),
	}
}

func cpuModel(ctx context.Context) string {
	switch runtime.GOOS {
	case "darwin":
		if out, err := exec.CommandContext(ctx, "sysctl", "-n", "machdep.cpu.brand_string").Output(); err == nil {
			return strings.TrimSpace(string(out))
		}
	case "linux":
		info, err := os.ReadFile("/proc/cpuinfo")
		if err != nil {
			break
		}
		for line := range strings.Lines(string(info)) {
			if key, value, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(key) == "model name" {
				return strings.TrimSpace(value)
			}
		}
	}
	return "unknown"
}

func (r report) write(path string) error {
	body, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return os.WriteFile(path, append(body, '\n'), 0o600)
}

// percentile returns the smallest sample that at least p percent of the samples
// do not exceed (the nearest-rank method). sorted must not be empty.
func percentile(sorted []time.Duration, p float64) time.Duration {
	rank := int(math.Ceil(p / 100 * float64(len(sorted))))
	return sorted[min(max(rank, 1), len(sorted))-1]
}

func ms(d time.Duration) float64 {
	return math.Round(float64(d)/float64(time.Millisecond)*1000) / 1000
}

const benchUsage = `usage: ff bench <experiment> [-database URL] [-reps n] [-note text] [-out file]
  queue       [-claimers list] [-shards n]
  scaling     [-workers list] [-suites list] [-bin dir]
  scheduling  [-workers n] [-parallel list] [-bin dir]
  flake       [-budgets list] [-parallel n] [-timeout duration] [-bin dir]   (no database)
  crash       [-runs n] [-workers n] [-parallel n] [-kill-min d] [-kill-max d] [-seed n] [-bin dir]
  cache       [-suites list] [-workers n] [-parallel n] [-bin dir]`

// experiment runs one experiment, printing as it goes.
type experiment func(ctx context.Context, database string, reps int, out io.Writer) (report, error)

// bench runs one experiment and writes its results file.
func bench(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	usage := func(problem any) int {
		_, _ = fmt.Fprintf(stderr, "ff: %v\n%s\n", problem, benchUsage)
		return exitError
	}
	if len(args) == 0 {
		return usage("name an experiment")
	}
	name := args[0]
	flags := flag.NewFlagSet("ff bench "+name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	// The environment variable keeps a password out of the process list.
	database := flags.String("database", "", "PostgreSQL URL; defaults to $FLAKEFLEET_DATABASE_URL")
	reps := flags.Int("reps", 0, "repetitions of each case; 5 by default, 1 for crash")
	out := flags.String("out", "results/"+name+".json", "results file")
	note := flags.String("note", "", "what the program cannot see, such as where the database runs")

	needsDatabase, defaultReps := true, 5
	// prepare reads the experiment's own flags, and describes them for the file.
	var prepare func() (experiment, string, error)
	switch name {
	case "queue":
		claimers := flags.String("claimers", "1,8,32", "numbers of concurrent claimers to compare")
		shards := flags.Int("shards", 2000, "shards claimed in each repetition")
		prepare = func() (experiment, string, error) {
			levels, err := numbers(*claimers)
			if err == nil && *shards < 1 {
				err = errors.New("-shards must be at least 1")
			}
			run := func(ctx context.Context, database string, reps int, out io.Writer) (report, error) {
				return benchQueue(ctx, database, levels, *shards, reps, out)
			}
			return run, fmt.Sprintf("-claimers %s -shards %d", *claimers, *shards), err
		}
	case "scaling":
		workers := flags.String("workers", "1,2,4,8", "numbers of workers to compare")
		suites := flags.String("suites", "sleep,cpu", "suites to run")
		bin := flags.String("bin", "bin", "directory with coordinator, worker and <suite>.test")
		prepare = func() (experiment, string, error) {
			levels, err := numbers(*workers)
			run := func(ctx context.Context, database string, reps int, out io.Writer) (report, error) {
				return benchScaling(ctx, scaling{
					bin: *bin, database: database, suites: strings.Split(*suites, ","), workers: levels, reps: reps,
				}, out)
			}
			return run, fmt.Sprintf("-workers %s -suites %s", *workers, *suites), err
		}
	case "scheduling":
		workers := flags.Int("workers", 4, "number of workers")
		parallel := flags.String("parallel", "1,4", "tests at once per worker, to compare")
		bin := flags.String("bin", "bin", "directory with coordinator, worker and mixed.test")
		prepare = func() (experiment, string, error) {
			levels, err := numbers(*parallel)
			if err == nil && *workers < 1 {
				err = errors.New("-workers must be at least 1")
			}
			run := func(ctx context.Context, database string, reps int, out io.Writer) (report, error) {
				return benchScheduling(ctx, scheduling{
					bin: *bin, database: database, workers: *workers, parallel: levels, reps: reps,
				}, out)
			}
			return run, fmt.Sprintf("-workers %d -parallel %s", *workers, *parallel), err
		}
	case "flake":
		needsDatabase = false
		budgets := flags.String("budgets", "1,3,5,10", "rerun budgets to compare")
		parallel := flags.Int("parallel", 32, "tests at once")
		timeout := flags.Duration("timeout", 5*time.Second, "time limit of one test")
		bin := flags.String("bin", "bin", "directory with the sample suites")
		prepare = func() (experiment, string, error) {
			levels, err := numbers(*budgets)
			if err == nil && (*parallel < 1 || *timeout <= 0) {
				err = errors.New("-parallel and -timeout must be above zero")
			}
			run := func(ctx context.Context, _ string, reps int, out io.Writer) (report, error) {
				return benchFlake(ctx, flakiness{
					bin: *bin, budgets: levels, parallel: *parallel, timeout: *timeout, reps: reps,
				}, out)
			}
			return run, fmt.Sprintf("-budgets %s -parallel %d -timeout %s", *budgets, *parallel, *timeout), err
		}
	case "crash":
		defaultReps = 1
		runs := flags.Int("runs", 1000, "runs to submit, of 20 tests each")
		workers := flags.Int("workers", 8, "workers alive at any time")
		parallel := flags.Int("parallel", 4, "tests at once per worker")
		killMin := flags.Duration("kill-min", time.Second, "shortest time between kills")
		killMax := flags.Duration("kill-max", 3*time.Second, "longest time between kills")
		seed := flags.Uint64("seed", 1, "seed of the random choice of when and whom to kill")
		bin := flags.String("bin", "bin", "directory with coordinator, worker and crash.test")
		prepare = func() (experiment, string, error) {
			var err error
			if *runs < 1 || *workers < 1 || *parallel < 1 || *killMin <= 0 || *killMax < *killMin {
				err = errors.New("counts and times must be above zero, and -kill-max at least -kill-min")
			}
			run := func(ctx context.Context, database string, reps int, out io.Writer) (report, error) {
				return benchCrash(ctx, crashes{
					bin: *bin, database: database, runs: *runs, workers: *workers, parallel: *parallel,
					killMin: *killMin, killMax: *killMax, seed: *seed, reps: reps,
				}, out)
			}
			return run, fmt.Sprintf("-runs %d -workers %d -parallel %d -kill-min %s -kill-max %s -seed %d",
				*runs, *workers, *parallel, *killMin, *killMax, *seed), err
		}
	case "cache":
		suites := flags.String("suites", "mixed,shop,library", "suites to run twice")
		workers := flags.Int("workers", 4, "number of workers")
		parallel := flags.Int("parallel", 4, "tests at once per worker")
		bin := flags.String("bin", "bin", "directory with coordinator, worker and <suite>.test")
		prepare = func() (experiment, string, error) {
			var err error
			if *workers < 1 || *parallel < 1 {
				err = errors.New("-workers and -parallel must be at least 1")
			}
			run := func(ctx context.Context, database string, reps int, out io.Writer) (report, error) {
				return benchCache(ctx, caching{
					bin: *bin, database: database, suites: strings.Split(*suites, ","),
					workers: *workers, parallel: *parallel, reps: reps,
				}, out)
			}
			return run, fmt.Sprintf("-suites %s -workers %d -parallel %d", *suites, *workers, *parallel), err
		}
	default:
		return usage("unknown experiment " + name)
	}

	if err := flags.Parse(args[1:]); err != nil {
		return exitError
	}
	if *database == "" {
		*database = os.Getenv("FLAKEFLEET_DATABASE_URL")
	}
	if *reps == 0 {
		*reps = defaultReps
	}
	run, described, err := prepare()
	switch {
	case err != nil:
		return usage(err)
	case needsDatabase && *database == "":
		return usage("a database is required")
	case *reps < 1 || flags.NArg() != 0:
		return usage("-reps must not be negative, and no other arguments are taken")
	}

	result, err := run(ctx, *database, *reps, stdout)
	if err == nil {
		result.Command = fmt.Sprintf("ff bench %s %s -reps %d", name, described, *reps)
		result.Recorded = time.Now().UTC().Truncate(time.Second)
		result.Machine = thisMachine(ctx)
		if *note != "" {
			result.Command += fmt.Sprintf(" -note %q", *note)
			result.Notes = append(result.Notes, *note)
		}
		err = result.write(*out)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "ff:", err)
		return exitError
	}
	_, _ = fmt.Fprintln(stdout, "wrote", *out)
	return exitOK
}

// numbers reads a comma-separated list of positive numbers, in rising order.
func numbers(list string) ([]int, error) {
	var out []int
	for field := range strings.SplitSeq(list, ",") {
		var n int
		if _, err := fmt.Sscanf(field, "%d", &n); err != nil || n < 1 || fmt.Sprint(n) != field {
			return nil, fmt.Errorf("%q is not a positive number", field)
		}
		out = append(out, n)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}
