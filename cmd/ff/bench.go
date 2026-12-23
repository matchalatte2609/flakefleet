package main

import (
	"context"
	"encoding/json"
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

const benchUsage = "usage: ff bench queue [-database URL] [-claimers list] [-shards n] [-reps n] [-note text] [-out file]"

// bench runs one experiment and writes its results file.
func bench(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "queue" {
		_, _ = fmt.Fprintln(stderr, benchUsage)
		return exitError
	}
	flags := flag.NewFlagSet("ff bench queue", flag.ContinueOnError)
	flags.SetOutput(stderr)
	// The environment variable keeps a password out of the process list.
	database := flags.String("database", "", "PostgreSQL URL; defaults to $FLAKEFLEET_DATABASE_URL")
	claimers := flags.String("claimers", "1,8,32", "numbers of concurrent claimers to compare")
	shards := flags.Int("shards", 2000, "shards claimed in each repetition")
	reps := flags.Int("reps", 5, "repetitions of each number of claimers")
	out := flags.String("out", "results/queue.json", "results file")
	note := flags.String("note", "", "what the program cannot see, such as where the database runs")
	if err := flags.Parse(args[1:]); err != nil {
		return exitError
	}
	if *database == "" {
		*database = os.Getenv("FLAKEFLEET_DATABASE_URL")
	}
	levels, err := numbers(*claimers)
	if err != nil || *database == "" || *shards < 1 || *reps < 1 || flags.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, benchUsage)
		_, _ = fmt.Fprintln(stderr, "a database is required, and every number must be at least 1")
		return exitError
	}

	result, err := benchQueue(ctx, *database, levels, *shards, *reps, stdout)
	if err == nil {
		result.Command = fmt.Sprintf("ff bench queue -claimers %s -shards %d -reps %d", *claimers, *shards, *reps)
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
