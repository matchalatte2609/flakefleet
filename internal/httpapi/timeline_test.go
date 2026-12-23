package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
)

func TestTimeline(t *testing.T) {
	clock := core.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	store := fake.NewStore(clock, core.DetectorFunc(
		func(current, _ []core.Outcome, budget int) core.TestState { return core.Decide(current, budget) }))
	run, err := store.CreateRun(t.Context(), core.RunSpec{
		Binary: core.Binary{Hash: "h"}, RerunBudget: 1,
		Shards: [][]core.Test{{{Name: "TestFlaky"}, {Name: "TestLater"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.NewHandler(store, nil, 1)
	get := func(id core.RunID, wantCode int) (httpapi.Timeline, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/"+string(id)+"/timeline", nil))
		if rec.Code != wantCode {
			t.Fatalf("status %d, want %d: %s", rec.Code, wantCode, rec.Body)
		}
		body := rec.Body.String()
		var out httpapi.Timeline
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
		return out, body
	}

	if empty, body := get(run.ID, http.StatusOK); len(empty.Executions) != 0 || !strings.Contains(body, `"executions":[]`) {
		t.Fatalf("before any claim: %s", body)
	}

	record := func(worker core.WorkerID, outcome core.Outcome, takes time.Duration) {
		t.Helper()
		shard, lease, err := store.Claim(t.Context(), worker, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		clock.Advance(takes)
		var results []core.Result
		for _, test := range shard.Tests {
			results = append(results, core.Result{TestID: test.ID, Outcome: outcome, Duration: takes, Output: []byte("secret")})
		}
		if _, err := store.Record(t.Context(), lease, results); err != nil {
			t.Fatal(err)
		}
	}
	clock.Advance(time.Second)
	record("w1", core.OutcomeFailed, 2*time.Second) // both are queued again
	record("w2", core.OutcomePassed, time.Second)

	got, body := get(run.ID, http.StatusOK)
	if strings.Contains(body, "secret") || strings.Contains(body, "c2VjcmV0") {
		t.Errorf("the timeline holds test output: %s", body)
	}
	if len(got.Executions) != 4 {
		t.Fatalf("got %d executions: %s", len(got.Executions), body)
	}
	first, last := got.Executions[0], got.Executions[3]
	if first.Worker != "w1" || first.Execution != 1 || first.Attempt != 1 || first.StartMS != 1000 || first.DurationMS != 2000 {
		t.Errorf("first = %+v", first)
	}
	if last.Worker != "w2" || last.Execution != 2 || last.Attempt != 2 || last.StartMS != 3000 || last.Outcome != core.OutcomePassed {
		t.Errorf("last = %+v", last)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/999999/timeline", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown run: status %d", rec.Code)
	}
}
