package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"
)

// schedulingRow is what was measured for one order and one kind of worker.
type schedulingRow struct {
	Order    string `json:"order"`
	Workers  int    `json:"workers"`
	Parallel int    `json:"parallel"`
	Tests    int    `json:"tests"`
	// Seconds from submitting a run until it was done, over the repetitions.
	MedianS float64 `json:"median_s"`
	MinS    float64 `json:"min_s"`
	MaxS    float64 `json:"max_s"`
}

type scheduling struct {
	// bin holds coordinator, worker and mixed.test.
	bin      string
	database string
	workers  int
	// parallel lists the numbers of tests at once per worker to compare.
	parallel []int
	reps     int
}

// benchScheduling times runs scheduled in arrival order and longest-first.
func benchScheduling(ctx context.Context, cfg scheduling, out io.Writer) (report, error) {
	took := map[string][]time.Duration{}
	tests := 0
	for rep := range cfg.reps {
		for _, parallel := range cfg.parallel {
			// Which order goes first alternates, so that neither always does.
			orders := []string{"arrival", "longest"}
			if rep%2 == 1 {
				slices.Reverse(orders)
			}
			for _, order := range orders {
				run, err := timeRun(ctx, fleet{
					bin: cfg.bin, database: cfg.database, suite: "mixed",
					workers: cfg.workers, parallel: parallel,
					coordinatorArgs: []string{"-order", order}, warmUp: true,
				})
				if err != nil {
					return report{}, fmt.Errorf("%s order, -parallel %d: %w", order, parallel, err)
				}
				// Without this, a sharder that was never used would look like a result.
				if reordered := !slices.Equal(run.names, run.warmUpNames); reordered != (order == "longest") {
					return report{}, errors.New(order + " order did not schedule as expected")
				}
				key := fmt.Sprintf("%s/%d", order, parallel)
				took[key] = append(took[key], run.took)
				tests = len(run.names)
				if _, err := fmt.Fprintf(out, "rep %2d: -parallel %d %-8s %6.2f s\n",
					rep+1, parallel, order, run.took.Seconds()); err != nil {
					return report{}, err
				}
			}
		}
	}

	var rows []schedulingRow
	if _, err := fmt.Fprintf(out, "\n%8s %-8s %9s %7s %7s\n", "parallel", "order", "median s", "min", "max"); err != nil {
		return report{}, err
	}
	for _, parallel := range cfg.parallel {
		for _, order := range []string{"arrival", "longest"} {
			all := took[fmt.Sprintf("%s/%d", order, parallel)]
			slices.Sort(all)
			row := schedulingRow{
				Order: order, Workers: cfg.workers, Parallel: parallel, Tests: tests,
				MedianS: seconds(percentile(all, 50)), MinS: seconds(all[0]), MaxS: seconds(all[len(all)-1]),
			}
			rows = append(rows, row)
			if _, err := fmt.Fprintf(out, "%8d %-8s %9.2f %7.2f %7.2f\n",
				parallel, order, row.MedianS, row.MinS, row.MaxS); err != nil {
				return report{}, err
			}
		}
	}
	return report{
		Experiment:  "scheduling",
		Repetitions: cfg.reps,
		Notes: []string{
			"Time from submitting a run until it was done, with a real coordinator and worker processes " +
				"on one machine and PostgreSQL. Each measured run follows a warm-up run on the same schema.",
			"mixed: 160 tests that wait, 25.5 s in all, the longest 1.46 s. " +
				"Their lengths were drawn from a log-normal distribution.",
			"Longest-first sorts by the warm-up's durations and hands out shards of 10 tests in that order. " +
				"A worker takes a whole shard at once.",
		},
		Results: rows,
	}, nil
}
