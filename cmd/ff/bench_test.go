package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/corpus"
	"github.com/matchalatte2609/flakefleet/internal/core"
)

func TestPercentile(t *testing.T) {
	var samples []time.Duration
	for i := 1; i <= 200; i++ {
		samples = append(samples, time.Duration(i))
	}
	for p, want := range map[float64]time.Duration{0: 1, 50: 100, 99: 198, 100: 200} {
		if got := percentile(samples, p); got != want {
			t.Errorf("percentile %v = %d, want %d", p, got, want)
		}
	}
	if got := percentile(samples[:1], 99); got != 1 {
		t.Errorf("percentile of one sample = %d", got)
	}
}

func TestNumbers(t *testing.T) {
	if got, err := numbers("32,1,8,1"); err != nil || !slices.Equal(got, []int{1, 8, 32}) {
		t.Errorf("numbers = %v, %v", got, err)
	}
	for _, bad := range []string{"", "0", "-1", "2x", "1,,2"} {
		if got, err := numbers(bad); err == nil {
			t.Errorf("numbers(%q) = %v, want an error", bad, got)
		}
	}
}

func TestBenchQueue(t *testing.T) {
	url := os.Getenv("FLAKEFLEET_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FLAKEFLEET_TEST_DATABASE_URL is not set")
	}
	t.Setenv("FLAKEFLEET_DATABASE_URL", url)
	path := filepath.Join(t.TempDir(), "results", "queue.json")
	var out, errOut strings.Builder
	args := []string{"bench", "queue", "-claimers", "1,4", "-shards", "20", "-reps", "2", "-out", path}
	if code := command(context.Background(), args, &out, &errOut); code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Machine     machine
		Repetitions int
		Results     []queueRow
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Repetitions != 2 || got.Machine.CPUs < 1 || len(got.Results) != 2 {
		t.Fatalf("results file:\n%s", body)
	}
	for _, row := range got.Results {
		if row.Claims != 40 || row.P50MS <= 0 || row.P99MS < row.P50MS {
			t.Errorf("row = %+v", row)
		}
	}
}

// scripted answers each execution with the next outcome of its list.
type scripted struct{ outcomes []core.Outcome }

func (s *scripted) Run(context.Context, core.Binary, core.Test) (core.Result, error) {
	next := s.outcomes[0]
	s.outcomes = s.outcomes[1:]
	return core.Result{Outcome: next, Duration: time.Second}, nil
}

func TestFlakeTally(t *testing.T) {
	const pass, fail = core.OutcomePassed, core.OutcomeFailed
	// A flaky test that passes on its third rerun is caught only with that many.
	var flaky corpus.Entry
	for _, e := range corpus.Key() {
		if e.Kind == corpus.KindFlaky && e.FailureRate == 0.5 {
			flaky = e
			break
		}
	}
	runner := &scripted{outcomes: []core.Outcome{fail, fail, fail, pass, fail}}
	executions, err := runUntilPass(context.Background(), runner, core.Binary{}, core.Test{}, 10)
	if err != nil || len(executions) != 4 {
		t.Fatalf("executions = %v, %v", executions, err)
	}
	reps := [][]history{{{name: flaky.Name, executions: executions}}}

	for budget, want := range map[int]struct {
		recall, extra float64
		failed        int
	}{1: {0, 100, 1}, 3: {1, 300, 0}, 10: {1, 300, 0}} {
		row, err := tallyBudget(reps, budget)
		if err != nil {
			t.Fatal(err)
		}
		if row.Recall != want.recall || row.ExtraExecutionsPct != want.extra || row.ExtraTimePct != want.extra ||
			len(row.ByRate) != 1 || row.ByRate[0].ReportedAs.Failed != want.failed {
			t.Errorf("budget %d: %+v", budget, row)
		}
	}
}
