package httpapi

import (
	"net/http"
	"slices"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// These answers say why a run failed, for the MCP tools. They can hold what a
// test printed, which only built-in suites should be trusted with.

// Failures is the answer to GET /api/runs/{id}/failures: the tests of a run
// that ended FAILED, TIMED_OUT or FLAKY, in the run's order.
type Failures struct {
	RunID core.RunID `json:"run_id"`
	// Done is false while tests without a final state could still fail.
	Done  bool   `json:"done"`
	Tests []Test `json:"tests"`
}

// Attempts is the answer to GET /api/runs/{id}/tests/{test}/attempts: the
// recorded executions of one test, oldest first.
type Attempts struct {
	RunID    core.RunID `json:"run_id"`
	Test     Test       `json:"test"`
	Attempts []Attempt  `json:"attempts"`
}

// Attempt is one recorded execution.
type Attempt struct {
	// Lease is the fencing number of the lease it ran under.
	Lease      int64         `json:"lease"`
	Worker     core.WorkerID `json:"worker"`
	Outcome    core.Outcome  `json:"outcome"`
	DurationMS float64       `json:"duration_ms"`
	RecordedAt time.Time     `json:"recorded_at"`
	// Output is what the test printed, shortened from the start by the worker.
	Output string `json:"output"`
}

// History is the answer to GET /api/runs/{id}/tests/{test}/history: every
// recorded outcome of the test's name at the run's binary hash, across all
// runs, oldest first.
type History struct {
	Name       string         `json:"name"`
	BinaryHash string         `json:"binary_hash"`
	Outcomes   []core.Outcome `json:"outcomes"`
}

func toTest(t core.TestStatus) Test {
	return Test{ID: t.ID, Name: t.Name, State: t.State, Worker: t.Worker, Cached: t.Cached}
}

func (a *api) failures(w http.ResponseWriter, r *http.Request) {
	run, tests, ok := a.load(w, r)
	if !ok {
		return
	}
	out := Failures{RunID: run.ID, Done: true, Tests: []Test{}}
	for _, t := range tests {
		out.Done = out.Done && t.State.Final()
		switch t.State {
		case core.StateFailed, core.StateTimedOut, core.StateFlaky:
			out.Tests = append(out.Tests, toTest(t))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *api) attempts(w http.ResponseWriter, r *http.Request) {
	run, test, ok := a.loadTest(w, r)
	if !ok {
		return
	}
	executions, err := a.runs.Executions(r.Context(), test.ID)
	if err != nil {
		writeFailure(w, err)
		return
	}
	out := Attempts{RunID: run.ID, Test: toTest(test), Attempts: []Attempt{}}
	for _, e := range executions {
		out.Attempts = append(out.Attempts, Attempt{
			Lease: e.Attempt, Worker: e.Worker, Outcome: e.Outcome, DurationMS: milliseconds(e.Duration),
			RecordedAt: e.RecordedAt, Output: string(e.Output),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *api) history(w http.ResponseWriter, r *http.Request) {
	run, test, ok := a.loadTest(w, r)
	if !ok {
		return
	}
	outcomes, err := a.runs.History(r.Context(), run.BinaryHash, test.Name)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, History{
		Name: test.Name, BinaryHash: run.BinaryHash, Outcomes: append([]core.Outcome{}, outcomes...),
	})
}

// load reads the run named in the path and its tests. It answers the request
// itself if it cannot.
func (a *api) load(w http.ResponseWriter, r *http.Request) (core.Run, []core.TestStatus, bool) {
	run, err := a.runs.Run(r.Context(), core.RunID(r.PathValue("id")))
	if err != nil {
		writeFailure(w, err)
		return core.Run{}, nil, false
	}
	tests, err := a.runs.Tests(r.Context(), run.ID)
	if err != nil {
		writeFailure(w, err)
		return core.Run{}, nil, false
	}
	return run, tests, true
}

// loadTest is load for one test, which has to belong to the run.
func (a *api) loadTest(w http.ResponseWriter, r *http.Request) (core.Run, core.TestStatus, bool) {
	run, tests, ok := a.load(w, r)
	if !ok {
		return core.Run{}, core.TestStatus{}, false
	}
	id := core.TestID(r.PathValue("test"))
	i := slices.IndexFunc(tests, func(t core.TestStatus) bool { return t.ID == id })
	if i < 0 {
		writeError(w, http.StatusNotFound, "no such test in this run")
		return core.Run{}, core.TestStatus{}, false
	}
	return run, tests[i], true
}
