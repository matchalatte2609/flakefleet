package httpapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// killPause is how long a visitor waits between two kills.
const killPause = 10 * time.Second

// Killer tells a worker to die, as rpc.Server does.
type Killer interface {
	Kill(worker core.WorkerID)
}

// KillRequest is the body of POST /api/runs/{id}/kill.
type KillRequest struct {
	Worker core.WorkerID `json:"worker"`
}

// WithKill adds POST /api/runs/{id}/kill, the kill button of the demo. It needs
// WithLimits: a visitor can only kill a worker that holds a test of their own
// unfinished run, and then not again for a while.
func WithKill(killer Killer) Option {
	return func(a *api) { a.killer = killer }
}

func (a *api) kill(w http.ResponseWriter, r *http.Request) {
	// A page on another site cannot send this without asking first.
	if r.Header.Get("Content-Type") != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "send JSON")
		return
	}
	var req KillRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil || req.Worker == "" {
		writeError(w, http.StatusBadRequest, "the body must be JSON with a worker")
		return
	}
	id := core.RunID(r.PathValue("id"))
	l := a.limiter
	visitor := l.visitor(r)

	l.mu.Lock()
	defer l.mu.Unlock()
	active, ok := l.active[visitor]
	if !ok || active.id != id {
		writeError(w, http.StatusForbidden, "you can only kill workers of a run you started, while it is going")
		return
	}
	now := a.clock.Now()
	if now.Before(active.nextKill) {
		writeError(w, http.StatusTooManyRequests, "wait a few seconds before the next kill")
		return
	}
	tests, err := a.runs.Tests(r.Context(), id)
	if err != nil {
		writeFailure(w, err)
		return
	}
	if !slices.ContainsFunc(tests, func(t core.TestStatus) bool {
		return t.State == core.StateLeased && t.Worker == req.Worker
	}) {
		writeError(w, http.StatusConflict, "that worker holds no test of this run")
		return
	}
	a.killer.Kill(req.Worker)
	active.nextKill = now.Add(killPause)
	l.active[visitor] = active
	w.WriteHeader(http.StatusAccepted)
}
