package main

import (
	"context"
	"fmt"
	"io"
	"math"
	"slices"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// cacheRow is what was measured for one suite.
type cacheRow struct {
	Suite string `json:"suite"`
	Tests int    `json:"tests"`
	// Cached counts the tests of the second run that the cache answered, and
	// HitRatePct is their share of all tests. Only clean passes can be cached.
	Cached     int     `json:"cached"`
	Passed     int     `json:"passed_cleanly_first"`
	HitRatePct float64 `json:"hit_rate_pct"`
	// Medians over the repetitions of the time from submitting a run until it
	// was done.
	FirstS       float64 `json:"first_median_s"`
	SecondS      float64 `json:"second_median_s"`
	TimeSavedPct float64 `json:"time_saved_pct"`
}

type caching struct {
	// bin holds coordinator, worker and a <suite>.test for each suite.
	bin, database     string
	suites            []string
	workers, parallel int
	reps              int
}

// benchCache times a first run and an unchanged second run, both asking for
// the cache.
func benchCache(ctx context.Context, cfg caching, out io.Writer) (report, error) {
	var rows []cacheRow
	if _, err := fmt.Fprintf(out, "%-8s %5s %6s %8s %8s %8s\n",
		"suite", "tests", "cached", "first s", "second s", "saved"); err != nil {
		return report{}, err
	}
	for _, suite := range cfg.suites {
		var first, second []time.Duration
		var cached, passed, tests []int
		for range cfg.reps {
			run, err := timeRun(ctx, fleet{
				bin: cfg.bin, database: cfg.database, suite: suite, workers: cfg.workers, parallel: cfg.parallel,
				coordinatorArgs: []string{"-test-timeout", "5s"}, warmUp: true, cache: true, anyState: true,
			})
			if err != nil {
				return report{}, fmt.Errorf("%s: %w", suite, err)
			}
			hits, clean := 0, 0
			for _, t := range run.run.Tests {
				if t.Cached {
					hits++
				}
				if t.State == core.StatePassed {
					clean++
				}
			}
			first, second = append(first, run.warmUpTook), append(second, run.took)
			cached, passed, tests = append(cached, hits), append(passed, clean), append(tests, len(run.run.Tests))
		}
		slices.Sort(first)
		slices.Sort(second)
		slices.Sort(cached)
		slices.Sort(passed)
		middle := (cfg.reps - 1) / 2
		row := cacheRow{
			Suite: suite, Tests: tests[0], Cached: cached[middle], Passed: passed[middle],
			HitRatePct: math.Round(float64(cached[middle])/float64(tests[0])*1000) / 10,
			FirstS:     seconds(percentile(first, 50)), SecondS: seconds(percentile(second, 50)),
		}
		row.TimeSavedPct = math.Round((1-row.SecondS/row.FirstS)*1000) / 10
		rows = append(rows, row)
		if _, err := fmt.Fprintf(out, "%-8s %5d %6d %8.2f %8.2f %7.1f%%\n",
			suite, row.Tests, row.Cached, row.FirstS, row.SecondS, row.TimeSavedPct); err != nil {
			return report{}, err
		}
	}
	return report{
		Experiment:  "cache",
		Repetitions: cfg.reps,
		Notes: []string{
			fmt.Sprintf("A first run on an empty database and then the same run again, both asking for the cache, "+
				"with %d workers of %d tests at once and a 5 s time limit per test.", cfg.workers, cfg.parallel),
			"mixed holds only passing tests. The other suites also hold failing, hanging and flaky ones, " +
				"which are never cached and run again with all their reruns.",
		},
		Results: rows,
	}, nil
}
