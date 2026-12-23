package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
)

func TestInspect(t *testing.T) {
	store := fake.NewStore(core.SystemClock{}, core.DetectorFunc(
		func(current, _ []core.Outcome, budget int) core.TestState { return core.Decide(current, budget) }))
	run, err := store.CreateRun(t.Context(), core.RunSpec{
		Binary: core.Binary{Path: "sample.test", Hash: "hash-1"},
		Shards: [][]core.Test{{{Name: "TestGood"}, {Name: "TestBad"}, {Name: "TestWaiting"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	shard, lease, err := store.Claim(t.Context(), "w1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	good, bad := shard.Tests[0].ID, shard.Tests[1].ID
	if _, err := store.Record(t.Context(), lease, []core.Result{
		{TestID: good, Outcome: core.OutcomePassed},
		{TestID: bad, Outcome: core.OutcomeFailed, Duration: 1500 * time.Microsecond, Output: []byte("want 2, got 3")},
	}); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.NewHandler(store, nil, 0)
	get := func(path string, code int, out any) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != code {
			t.Fatalf("GET %s = %d %s, want %d", path, rec.Code, rec.Body, code)
		}
		if out != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	base := "/api/runs/" + string(run.ID)

	var failures httpapi.Failures
	get(base+"/failures", http.StatusOK, &failures)
	if failures.Done || len(failures.Tests) != 1 || failures.Tests[0].Name != "TestBad" {
		t.Errorf("failures = %+v", failures)
	}
	var attempts httpapi.Attempts
	get(base+"/tests/"+string(bad)+"/attempts", http.StatusOK, &attempts)
	if len(attempts.Attempts) != 1 || attempts.Attempts[0].Output != "want 2, got 3" ||
		attempts.Attempts[0].DurationMS != 1.5 || attempts.Attempts[0].Worker != "w1" {
		t.Errorf("attempts = %+v", attempts)
	}
	var history httpapi.History
	get(base+"/tests/"+string(bad)+"/history", http.StatusOK, &history)
	if history.Name != "TestBad" || len(history.Outcomes) != 1 || history.Outcomes[0] != core.OutcomeFailed {
		t.Errorf("history = %+v", history)
	}
	get("/api/runs/999/failures", http.StatusNotFound, nil)
	get(base+"/tests/999/attempts", http.StatusNotFound, nil)
	get(base+"/tests/999/history", http.StatusNotFound, nil)
}
