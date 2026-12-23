package httpapi

import (
	"cmp"
	"net/http"
	"slices"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// Timeline is the answer to GET /api/runs/{id}/timeline: every execution of the
// run that has been recorded, earliest start first.
type Timeline struct {
	RunID      core.RunID          `json:"run_id"`
	Executions []TimelineExecution `json:"executions"`
}

// TimelineExecution is one recorded execution of one test. It leaves out what
// the test printed.
type TimelineExecution struct {
	TestID core.TestID   `json:"test_id"`
	Name   string        `json:"name"`
	Worker core.WorkerID `json:"worker"`
	// Attempt is the fencing number of the lease it ran under.
	Attempt int64 `json:"attempt"`
	// Execution counts the recorded executions of this test, from 1.
	Execution int          `json:"execution"`
	Outcome   core.Outcome `json:"outcome"`
	// StartMS is when it started, in milliseconds after the run was created.
	// It is an estimate: the time the result was recorded less its duration,
	// so it is late by however long the report took.
	StartMS    float64 `json:"start_ms"`
	DurationMS float64 `json:"duration_ms"`
}

func (a *api) timeline(w http.ResponseWriter, r *http.Request) {
	run, err := a.runs.Run(r.Context(), core.RunID(r.PathValue("id")))
	if err != nil {
		writeFailure(w, err)
		return
	}
	tests, err := a.runs.Tests(r.Context(), run.ID)
	if err != nil {
		writeFailure(w, err)
		return
	}
	out := Timeline{RunID: run.ID, Executions: []TimelineExecution{}}
	for _, test := range tests {
		// No worker has had it yet, so there is nothing to ask for.
		if test.Worker == "" {
			continue
		}
		executions, err := a.runs.Executions(r.Context(), test.ID)
		if err != nil {
			writeFailure(w, err)
			return
		}
		for i, e := range executions {
			start := e.RecordedAt.Sub(run.Created) - e.Duration
			out.Executions = append(out.Executions, TimelineExecution{
				TestID: test.ID, Name: test.Name, Worker: e.Worker, Attempt: e.Attempt,
				Execution: i + 1, Outcome: e.Outcome,
				StartMS:    milliseconds(max(start, 0)),
				DurationMS: milliseconds(e.Duration),
			})
		}
	}
	slices.SortStableFunc(out.Executions, func(x, y TimelineExecution) int { return cmp.Compare(x.StartMS, y.StartMS) })
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func milliseconds(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
