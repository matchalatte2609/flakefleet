package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"math"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/matchalatte2609/flakefleet/corpus"
	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/flake"
	"github.com/matchalatte2609/flakefleet/internal/worker"
)

// rateRow is what one budget did with the flaky tests of one failure rate,
// counted over tests and repetitions.
type rateRow struct {
	FailureRate float64 `json:"failure_rate"`
	Trials      int     `json:"trials"`
	ReportedAs  struct {
		Flaky  int `json:"flaky"`
		Passed int `json:"passed"`
		// Failed counts flaky tests that were taken for real failures.
		Failed int `json:"failed"`
	} `json:"reported_as"`
	Recall float64 `json:"recall"`
	// ExpectedRecall is p(1-p^budget): the first execution must fail and one of
	// the reruns pass.
	ExpectedRecall float64 `json:"expected_recall"`
}

// flakeRow is what was measured with one rerun budget.
type flakeRow struct {
	Budget    int       `json:"budget"`
	Precision float64   `json:"precision"`
	Recall    float64   `json:"recall"`
	ByRate    []rateRow `json:"by_rate"`
	// The extra cost of reruns over running every test once, in percent of
	// executions and of the time the tests took. Hanging tests take most of
	// that time, so it is also given without them.
	ExtraExecutionsPct  float64 `json:"extra_executions_pct"`
	ExtraTimePct        float64 `json:"extra_time_pct"`
	ExtraTimeNoHangsPct float64 `json:"extra_time_without_hangs_pct"`
}

// execution is one execution of a sample test.
type execution struct {
	outcome core.Outcome
	took    time.Duration
}

// history is everything one test did in one repetition: its executions until it
// passed, or until the largest budget was used up.
type history struct {
	name       string
	executions []execution
}

// runUntilPass executes a test until it passes, at most 1+budget times.
func runUntilPass(ctx context.Context, runner core.Runner, binary core.Binary, test core.Test, budget int) ([]execution, error) {
	var out []execution
	for range budget + 1 {
		result, err := runner.Run(ctx, binary, test)
		if err != nil {
			return nil, err
		}
		out = append(out, execution{outcome: result.Outcome, took: result.Duration})
		if result.Outcome == core.OutcomePassed {
			break
		}
	}
	return out, nil
}

// judge applies the rerun detector to a history under one budget, which may be
// smaller than the one it was recorded with. It returns the state the test ends
// in, and how many executions and how much time that took.
func judge(h history, budget int) (state core.TestState, executions int, took time.Duration) {
	var outcomes []core.Outcome
	for _, e := range h.executions {
		outcomes = append(outcomes, e.outcome)
		took += e.took
		if state = (flake.Rerun{}).Decide(outcomes, nil, budget); state.Final() {
			break
		}
	}
	return state, len(outcomes), took
}

// tallyBudget scores every repetition under one budget.
func tallyBudget(repetitions [][]history, budget int) (flakeRow, error) {
	key := map[string]corpus.Entry{}
	for _, e := range corpus.Key() {
		key[e.Name] = e
	}
	rates := map[float64]*rateRow{}
	var truePos, falsePos, falseNeg, tests, executions int
	var first, all, firstNoHangs, allNoHangs time.Duration
	for _, histories := range repetitions {
		states := map[string]core.TestState{}
		for _, h := range histories {
			state, n, took := judge(h, budget)
			states[h.name] = state
			tests++
			executions += n
			first += h.executions[0].took
			all += took
			entry := key[h.name]
			if entry.Kind != corpus.KindHangs {
				firstNoHangs += h.executions[0].took
				allNoHangs += took
			}
			if entry.Kind != corpus.KindFlaky {
				continue
			}
			rate := rates[entry.FailureRate]
			if rate == nil {
				rate = &rateRow{FailureRate: entry.FailureRate}
				rates[entry.FailureRate] = rate
			}
			rate.Trials++
			switch state {
			case core.StateFlaky:
				rate.ReportedAs.Flaky++
			case core.StatePassed:
				rate.ReportedAs.Passed++
			default:
				rate.ReportedAs.Failed++
			}
		}
		score, err := corpus.Score(states)
		if err != nil {
			return flakeRow{}, err
		}
		truePos += score.TruePositives
		falsePos += score.FalsePositives
		falseNeg += score.FalseNegatives
	}

	row := flakeRow{
		Budget:              budget,
		Precision:           ratio(truePos, truePos+falsePos),
		Recall:              ratio(truePos, truePos+falseNeg),
		ExtraExecutionsPct:  extraPct(float64(executions), float64(tests)),
		ExtraTimePct:        extraPct(float64(all), float64(first)),
		ExtraTimeNoHangsPct: extraPct(float64(allNoHangs), float64(firstNoHangs)),
	}
	for _, p := range slices.Sorted(maps.Keys(rates)) {
		rate := rates[p]
		rate.Recall = ratio(rate.ReportedAs.Flaky, rate.Trials)
		rate.ExpectedRecall = round4(p * (1 - math.Pow(p, float64(budget))))
		row.ByRate = append(row.ByRate, *rate)
	}
	return row, nil
}

func round4(x float64) float64 { return math.Round(x*10000) / 10000 }

func ratio(part, whole int) float64 {
	if whole == 0 {
		return 0
	}
	return round4(float64(part) / float64(whole))
}

func extraPct(all, once float64) float64 {
	if once == 0 {
		return 0
	}
	return math.Round((all/once-1)*1000) / 10
}

type flakiness struct {
	// bin holds <suite>.test for every suite of the corpus.
	bin     string
	budgets []int
	// parallel is how many tests run at once.
	parallel int
	timeout  time.Duration
	reps     int
}

// benchFlake runs the sample tests again and again and scores the rerun
// detector's verdicts under each budget against the answer key.
func benchFlake(ctx context.Context, cfg flakiness, out io.Writer) (report, error) {
	type job struct {
		binary core.Binary
		name   string
		rep    int
	}
	var samples []job
	for _, suite := range corpus.Suites() {
		path, err := filepath.Abs(filepath.Join(cfg.bin, suite+".test"))
		if err != nil {
			return report{}, err
		}
		hash, err := core.HashFile(path)
		if err != nil {
			return report{}, fmt.Errorf("suite %s (build it with make build): %w", suite, err)
		}
		listed, err := exec.CommandContext(ctx, path, "-test.list=^Test").Output()
		if err != nil {
			return report{}, fmt.Errorf("list the tests of %s: %w", suite, err)
		}
		for line := range strings.Lines(string(listed)) {
			if name := strings.TrimSpace(line); strings.HasPrefix(name, "Test") && !strings.ContainsAny(name, " \t") {
				samples = append(samples, job{binary: core.Binary{Path: path, Hash: hash}, name: name})
			}
		}
	}
	if len(samples) != len(corpus.Key()) {
		return report{}, fmt.Errorf("the suites hold %d tests and the key %d", len(samples), len(corpus.Key()))
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	budget := slices.Max(cfg.budgets)
	repetitions := make([][]history, cfg.reps)
	jobs := make(chan job)
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		done    int
		failure error
	)
	for range cfg.parallel {
		wg.Go(func() {
			for j := range jobs {
				executions, err := runUntilPass(ctx, worker.ProcessRunner{}, j.binary,
					core.Test{ID: core.TestID(j.name), Name: j.name, Timeout: cfg.timeout}, budget)
				mu.Lock()
				switch {
				case err != nil && failure == nil:
					failure = fmt.Errorf("%s: %w", j.name, err)
					cancel()
				case err == nil:
					repetitions[j.rep] = append(repetitions[j.rep], history{name: j.name, executions: executions})
					done++
					if done%(len(samples)*5) == 0 {
						_, _ = fmt.Fprintf(out, "%d of %d tests done\n", done, len(samples)*cfg.reps)
					}
				}
				mu.Unlock()
			}
		})
	}
feed:
	for rep := range cfg.reps {
		for _, j := range samples {
			j.rep = rep
			select {
			case jobs <- j:
			case <-ctx.Done():
				break feed
			}
		}
	}
	close(jobs)
	wg.Wait()
	if failure != nil {
		return report{}, failure
	}
	if err := ctx.Err(); err != nil {
		return report{}, err
	}

	var rows []flakeRow
	if _, err := fmt.Fprintf(out, "\n%6s %9s %7s %12s %11s\n",
		"budget", "precision", "recall", "extra execs", "extra time"); err != nil {
		return report{}, err
	}
	for _, b := range cfg.budgets {
		row, err := tallyBudget(repetitions, b)
		if err != nil {
			return report{}, err
		}
		rows = append(rows, row)
		if _, err := fmt.Fprintf(out, "%6d %9.3f %7.3f %11.1f%% %10.1f%%\n",
			b, row.Precision, row.Recall, row.ExtraExecutionsPct, row.ExtraTimePct); err != nil {
			return report{}, err
		}
	}
	return report{
		Experiment:  "flake",
		Repetitions: cfg.reps,
		Notes: []string{
			fmt.Sprintf("The %d sample tests, run by the worker's process runner, %d at once, with a %s time limit. "+
				"No coordinator or database: the detector's verdict depends only on a test's outcomes.",
				len(samples), cfg.parallel, cfg.timeout),
			"Every budget is judged on the same executions, and each repetition starts with no history.",
			"A repetition is one run of every test. Recall is per run: a flaky test that passes at once is " +
				"not rerun, so it cannot be caught.",
		},
		Results: rows,
	}, nil
}
