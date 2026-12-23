package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
)

type killed []core.WorkerID

func (k *killed) Kill(worker core.WorkerID) { *k = append(*k, worker) }

func TestKill(t *testing.T) {
	store, clock := newStubAborter(), core.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	var orders killed
	handler := httpapi.NewHandler(store, map[string]httpapi.Suite{
		"one": {Binary: core.Binary{Hash: "h"}, Tests: []core.Test{{Name: "TestA"}}},
	}, 0, httpapi.WithClock(clock), httpapi.WithShutdown(t.Context()),
		httpapi.WithLimits(httpapi.Limits{Aborter: store}), httpapi.WithKill(&orders))
	post := func(path, remote, contentType, body string) int {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.RemoteAddr, req.Header = remote, http.Header{"Content-Type": {contentType}}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	const me, other, json = "203.0.113.5:1", "203.0.113.6:1", "application/json"
	if code := post("/api/runs", me, json, `{"suite":"one"}`); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	kill := func(want int, run, remote, contentType, worker string) {
		t.Helper()
		if got := post("/api/runs/"+run+"/kill", remote, contentType, `{"worker":"`+worker+`"}`); got != want {
			t.Errorf("kill %q of run %s from %s: %d, want %d", worker, run, remote, got, want)
		}
	}
	kill(http.StatusConflict, "1", me, json, "w1") // It holds nothing yet.
	if _, _, err := store.Claim(t.Context(), "w1", time.Minute); err != nil {
		t.Fatal(err)
	}
	kill(http.StatusForbidden, "1", other, json, "w1")
	kill(http.StatusForbidden, "2", me, json, "w1")
	kill(http.StatusUnsupportedMediaType, "1", me, "text/plain", "w1")
	kill(http.StatusBadRequest, "1", me, json, "")
	kill(http.StatusConflict, "1", me, json, "w2")
	kill(http.StatusAccepted, "1", me, json, "w1")
	kill(http.StatusTooManyRequests, "1", me, json, "w1")
	clock.Advance(10 * time.Second)
	kill(http.StatusAccepted, "1", me, json, "w1")
	if len(orders) != 2 {
		t.Errorf("orders = %v, want two", orders)
	}
}
