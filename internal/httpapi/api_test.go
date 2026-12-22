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

func TestAPI(t *testing.T) {
	store := fake.NewStore(core.SystemClock{}, nil)
	var tests []core.Test
	for range 11 {
		tests = append(tests, core.Test{Name: "TestA", Timeout: time.Second})
	}
	handler := httpapi.NewHandler(store, map[string]httpapi.Suite{
		"sample": {Binary: core.Binary{Path: "sample.test", Hash: "hash-1"}, Tests: tests},
	}, 5)

	call := func(method, path, body string, wantCode int) httpapi.Run {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		if rec.Code != wantCode {
			t.Fatalf("%s %s: status %d, want %d: %s", method, path, rec.Code, wantCode, rec.Body)
		}
		var run httpapi.Run
		if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return run
	}

	created := call(http.MethodPost, "/api/runs", `{"suite":"sample"}`, http.StatusCreated)
	if created.ID == "" || created.BinaryHash != "hash-1" || created.Done || len(created.Tests) != 11 {
		t.Fatalf("created = %+v", created)
	}
	got := call(http.MethodGet, "/api/runs/"+string(created.ID), "", http.StatusOK)
	if got.Tests[0].State != core.StateQueued || got.Tests[0].Name != "TestA" {
		t.Errorf("got = %+v", got.Tests[0])
	}

	// Eleven tests make two shards.
	for _, want := range []int{10, 1} {
		shard, _, err := store.Claim(t.Context(), "w1", time.Minute)
		if err != nil || len(shard.Tests) != want {
			t.Fatalf("shard of %d tests, %v; want %d", len(shard.Tests), err, want)
		}
	}

	call(http.MethodPost, "/api/runs", `{"suite":"/bin/sh"}`, http.StatusNotFound)
	call(http.MethodPost, "/api/runs", `not json`, http.StatusBadRequest)
	call(http.MethodGet, "/api/runs/999999", "", http.StatusNotFound)
}
