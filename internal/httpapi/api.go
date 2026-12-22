package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// shardSize is how many tests go into one shard.
const shardSize = 10

// Suite is a test binary that the coordinator was started with. Clients can
// only run these, by name.
type Suite struct {
	Binary core.Binary
	Tests  []core.Test
}

// CreateRunRequest is the body of POST /api/runs.
type CreateRunRequest struct {
	Suite string `json:"suite"`
}

// Run is the answer to POST /api/runs and GET /api/runs/{id}.
type Run struct {
	ID         core.RunID `json:"id"`
	BinaryHash string     `json:"binary_hash"`
	// Done is true when every test has a final state.
	Done  bool   `json:"done"`
	Tests []Test `json:"tests"`
}

// Test is one test of a Run.
type Test struct {
	ID     core.TestID    `json:"id"`
	Name   string         `json:"name"`
	State  core.TestState `json:"state"`
	Worker core.WorkerID  `json:"worker,omitempty"`
}

type api struct {
	runs        core.Runs
	suites      map[string]Suite
	rerunBudget int
}

// NewHandler returns the JSON API.
func NewHandler(runs core.Runs, suites map[string]Suite, rerunBudget int) http.Handler {
	a := &api{runs: runs, suites: suites, rerunBudget: rerunBudget}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/runs", a.create)
	mux.HandleFunc("GET /api/runs/{id}", a.get)
	return mux
}

func (a *api) create(w http.ResponseWriter, r *http.Request) {
	var req CreateRunRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "the body must be JSON with a suite name")
		return
	}
	suite, ok := a.suites[req.Suite]
	if !ok {
		writeError(w, http.StatusNotFound, "no such suite")
		return
	}
	run, err := a.runs.CreateRun(r.Context(), core.RunSpec{
		Binary:      suite.Binary,
		Shards:      slices.Collect(slices.Chunk(suite.Tests, shardSize)),
		RerunBudget: a.rerunBudget,
	})
	if err != nil {
		writeFailure(w, err)
		return
	}
	a.writeRun(w, r, http.StatusCreated, run)
}

func (a *api) get(w http.ResponseWriter, r *http.Request) {
	run, err := a.runs.Run(r.Context(), core.RunID(r.PathValue("id")))
	if err != nil {
		writeFailure(w, err)
		return
	}
	a.writeRun(w, r, http.StatusOK, run)
}

func (a *api) writeRun(w http.ResponseWriter, r *http.Request, code int, run core.Run) {
	tests, err := a.runs.Tests(r.Context(), run.ID)
	if err != nil {
		writeFailure(w, err)
		return
	}
	out := Run{ID: run.ID, BinaryHash: run.BinaryHash, Done: true, Tests: []Test{}}
	for _, t := range tests {
		out.Done = out.Done && t.State.Final()
		out.Tests = append(out.Tests, Test{ID: t.ID, Name: t.Name, State: t.State, Worker: t.Worker})
	}
	writeJSON(w, code, out)
}

func writeFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, core.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such run")
		return
	}
	slog.Error("request failed", "error", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

func writeError(w http.ResponseWriter, code int, message string) {
	writeJSON(w, code, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Warn("write response", "error", err)
	}
}
