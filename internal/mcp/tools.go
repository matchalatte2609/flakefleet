package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
)

const (
	// maxFailures is how many failures list_failures names, and maxExcerpts
	// for how many of them it also reads the attempts.
	maxFailures = 50
	maxExcerpts = 8
	// maxAttempts and maxOutputs are how many attempts get_attempt_log lists,
	// and how many of those come with their output, counted from the latest.
	maxAttempts = 20
	maxOutputs  = 4
	// maxOutcomes is how many outcomes flake_history lists.
	maxOutcomes = 50
)

// identifier is a run id, test id or test name. A model may well send an id as
// a number, so both forms are taken.
type identifier string

func (id *identifier) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		var n json.Number
		if err := json.Unmarshal(data, &n); err != nil {
			return fmt.Errorf("want a string or a number, got %s", data)
		}
		s = n.String()
	}
	*id = identifier(strings.TrimSpace(s))
	return nil
}

type runInput struct {
	RunID identifier `json:"run_id"`
}

type testInput struct {
	RunID identifier `json:"run_id"`
	Test  identifier `json:"test"`
}

type attemptInput struct {
	RunID   identifier `json:"run_id"`
	Test    identifier `json:"test"`
	Attempt int        `json:"attempt,omitempty"`
}

// failureList is the result of list_failures.
type failureList struct {
	RunID core.RunID `json:"run_id"`
	// Finished is false while some tests have no final state.
	Finished   bool                   `json:"finished"`
	Summary    string                 `json:"summary"`
	TestCounts map[core.TestState]int `json:"test_counts"`
	// CachedPasses counts the passes taken from the cache.
	CachedPasses    int       `json:"cached_passes,omitempty"`
	Failures        []failure `json:"failures"`
	FailuresOmitted int       `json:"failures_omitted,omitempty"`
	OutputWarning   string    `json:"output_warning,omitempty"`
}

type failure struct {
	TestID core.TestID    `json:"test_id"`
	Name   string         `json:"name"`
	State  core.TestState `json:"state"`
	// Outcomes are those of the attempts in this run, oldest first.
	Outcomes []core.Outcome `json:"outcomes,omitempty"`
	// Output is the end of what the last attempt that did not pass printed.
	Output string `json:"output_of_last_failed_attempt,omitempty"`
	Note   string `json:"note,omitempty"`
}

// attemptLog is the result of get_attempt_log.
type attemptLog struct {
	RunID         core.RunID     `json:"run_id"`
	TestID        core.TestID    `json:"test_id"`
	Name          string         `json:"name"`
	State         core.TestState `json:"state"`
	Cached        bool           `json:"cached,omitempty"`
	TotalAttempts int            `json:"total_attempts"`
	Attempts      []attempt      `json:"attempts"`
	Note          string         `json:"note,omitempty"`
	OutputWarning string         `json:"output_warning,omitempty"`
}

type attempt struct {
	// Number counts the recorded attempts of the test in this run from 1.
	Number     int           `json:"attempt"`
	Outcome    core.Outcome  `json:"outcome"`
	Worker     core.WorkerID `json:"worker"`
	DurationMS float64       `json:"duration_ms"`
	RecordedAt string        `json:"recorded_at"`
	Output     string        `json:"output"`
}

// flakeHistory is the result of flake_history.
type flakeHistory struct {
	Name       string `json:"name"`
	BinaryHash string `json:"binary_hash"`
	Verdict    string `json:"verdict"`
	Executions int    `json:"executions"`
	Passed     int    `json:"passed"`
	Failed     int    `json:"failed"`
	TimedOut   int    `json:"timed_out"`
	// Latest are the last outcomes, oldest first.
	Latest []core.Outcome `json:"latest_outcomes"`
}

func (c *client) listFailures(ctx context.Context, in runInput) (failureList, error) {
	run, err := c.run(ctx, core.RunID(in.RunID))
	if err != nil {
		return failureList{}, err
	}
	out := failureList{
		RunID: run.ID, Finished: run.Done, TestCounts: map[core.TestState]int{}, Failures: []failure{},
	}
	var failed []httpapi.Test
	for _, t := range run.Tests {
		out.TestCounts[t.State]++
		if t.Cached {
			out.CachedPasses++
		}
		switch t.State {
		case core.StateFailed, core.StateTimedOut, core.StateFlaky:
			failed = append(failed, t)
		}
	}
	out.Summary = summary(run, out.TestCounts)

	// The real failures come before the flaky tests, so that the limits drop
	// the least important ones.
	rank := func(t httpapi.Test) int {
		if t.State == core.StateFlaky {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(failed, func(a, b httpapi.Test) int { return rank(a) - rank(b) })
	if len(failed) > maxFailures {
		out.FailuresOmitted = len(failed) - maxFailures
		failed = failed[:maxFailures]
	}

	for i, t := range failed {
		f := failure{TestID: t.ID, Name: t.Name, State: t.State}
		if i >= maxExcerpts {
			f.Note = "call get_attempt_log for the output"
			out.Failures = append(out.Failures, f)
			continue
		}
		log, err := c.attempts(ctx, run.ID, t.ID)
		if err != nil {
			return failureList{}, err
		}
		if len(log.Attempts) == 0 {
			f.Note = noAttempts(t)
		}
		for _, a := range log.Attempts {
			f.Outcomes = append(f.Outcomes, a.Outcome)
		}
		for _, a := range slices.Backward(log.Attempts) {
			if a.Outcome != core.OutcomePassed {
				f.Output, _ = excerpt(a.Output, excerptBytes)
				out.OutputWarning = outputWarning
				break
			}
		}
		out.Failures = append(out.Failures, f)
	}
	return out, nil
}

func summary(run httpapi.Run, counts map[core.TestState]int) string {
	broken := counts[core.StateFailed] + counts[core.StateTimedOut]
	flaky := counts[core.StateFlaky]
	text := fmt.Sprintf("%d of %d tests failed or timed out, and %d were flaky (failed, then passed on a rerun).",
		broken, len(run.Tests), flaky)
	if !run.Done {
		pending := counts[core.StateQueued] + counts[core.StateLeased]
		return fmt.Sprintf("The run is not finished: %d tests have no result yet and could still fail, "+
			"so call again later. So far %s", pending, text)
	}
	if broken == 0 {
		return "The run passed. " + text
	}
	return "The run failed. " + text
}

// noAttempts says why a test of a run has no recorded execution.
func noAttempts(t httpapi.Test) string {
	switch {
	case t.Cached:
		return "Passed from the cache: an earlier run passed it cleanly with the same test binary and " +
			"environment, so it was not executed in this run and has no output here."
	case t.State == core.StateTimedOut:
		return "No attempt was recorded: the run was most likely stopped at its time limit before this test finished."
	case t.State == core.StateFailed:
		return "No attempt was recorded: the test was given up because no worker reported a result before " +
			"its leases expired. Look at the workers, not the test."
	default:
		return "No attempt has been recorded yet: the test is waiting or running."
	}
}

// find returns the test of a run that has the given name or, failing that, id.
func (c *client) find(ctx context.Context, runID, nameOrID identifier) (httpapi.Run, httpapi.Test, error) {
	run, err := c.run(ctx, core.RunID(runID))
	if err != nil {
		return run, httpapi.Test{}, err
	}
	var named []httpapi.Test
	for _, t := range run.Tests {
		if t.Name == string(nameOrID) {
			named = append(named, t)
		}
	}
	switch len(named) {
	case 1:
		return run, named[0], nil
	case 0:
		for _, t := range run.Tests {
			if t.ID == core.TestID(nameOrID) {
				return run, t, nil
			}
		}
		given, _ := tail(string(nameOrID), 200)
		return run, httpapi.Test{}, fmt.Errorf("run %s has no test with the name or id %q. Give a name or "+
			"test_id as list_failures(run_id=%q) shows them", run.ID, given, run.ID)
	default:
		var ids []string
		for _, t := range named[:min(len(named), 20)] {
			ids = append(ids, fmt.Sprintf("%s (%s)", t.ID, t.State))
		}
		return run, httpapi.Test{}, fmt.Errorf("run %s has %d tests named %q; give one of these ids as test: %s",
			run.ID, len(named), nameOrID, strings.Join(ids, ", "))
	}
}

func (c *client) attemptLog(ctx context.Context, in attemptInput) (attemptLog, error) {
	run, test, err := c.find(ctx, in.RunID, in.Test)
	if err != nil {
		return attemptLog{}, err
	}
	log, err := c.attempts(ctx, run.ID, test.ID)
	if err != nil {
		return attemptLog{}, err
	}
	// The state is the one read with the attempts, which is the later of the two.
	test = log.Test
	total := len(log.Attempts)
	out := attemptLog{
		RunID: run.ID, TestID: test.ID, Name: test.Name, State: test.State, Cached: test.Cached,
		TotalAttempts: total, Attempts: []attempt{},
	}
	switch {
	case total == 0:
		out.Note = noAttempts(test)
		return out, nil
	case in.Attempt < 0 || in.Attempt > total:
		return attemptLog{}, fmt.Errorf("there is no attempt %d: %s has attempts 1 to %d in run %s",
			in.Attempt, test.Name, total, run.ID)
	case !test.State.Final():
		out.Note = "The test has no final state yet: it is waiting for or running another attempt."
	}

	first, last := max(0, total-maxAttempts), total
	limit := attemptBytes
	if in.Attempt > 0 {
		first, last, limit = in.Attempt-1, in.Attempt, singleBytes
	}
	for i := first; i < last; i++ {
		a := log.Attempts[i]
		text := "[not shown: pass this number as attempt to read it]"
		if in.Attempt > 0 || i >= total-maxOutputs {
			text, _ = excerpt(a.Output, limit)
		}
		out.Attempts = append(out.Attempts, attempt{
			Number: i + 1, Outcome: a.Outcome, Worker: a.Worker, DurationMS: a.DurationMS,
			RecordedAt: a.RecordedAt.UTC().Format(time.RFC3339Nano), Output: text,
		})
	}
	out.OutputWarning = outputWarning
	return out, nil
}

func (c *client) flakeHistory(ctx context.Context, in testInput) (flakeHistory, error) {
	run, test, err := c.find(ctx, in.RunID, in.Test)
	if err != nil {
		return flakeHistory{}, err
	}
	history, err := c.history(ctx, run.ID, test.ID)
	if err != nil {
		return flakeHistory{}, err
	}
	all := history.Outcomes
	out := flakeHistory{
		Name: history.Name, BinaryHash: history.BinaryHash, Executions: len(all),
		Latest: append([]core.Outcome{}, all[max(0, len(all)-maxOutcomes):]...),
	}
	for _, o := range all {
		switch o {
		case core.OutcomePassed:
			out.Passed++
		case core.OutcomeFailed:
			out.Failed++
		case core.OutcomeTimedOut:
			out.TimedOut++
		}
	}
	switch bad := out.Failed + out.TimedOut; {
	case len(all) == 0:
		out.Verdict = "No execution of this test is recorded for this binary."
	case out.Passed > 0 && bad > 0:
		out.Verdict = fmt.Sprintf("Flaky: the same binary has both passed and failed this test (%d of %d "+
			"executions did not pass).", bad, len(all))
	case bad > 0:
		out.Verdict = fmt.Sprintf("Never passed with this binary (%d executions), which points to a real "+
			"failure rather than flakiness.", len(all))
	default:
		out.Verdict = fmt.Sprintf("Has only passed with this binary (%d executions).", len(all))
	}
	return out, nil
}
