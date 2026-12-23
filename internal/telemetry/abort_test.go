package telemetry_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/telemetry"
)

// plain has no Abort, whatever the store inside it has.
type plain struct{ core.Store }

type aborting struct {
	core.Store
	aborted core.RunID
}

func (a *aborting) Abort(_ context.Context, id core.RunID) ([]core.TestStatus, error) {
	a.aborted = id
	return []core.TestStatus{{ID: "1", RunID: id, State: core.StateTimedOut}}, nil
}

func TestStoreKeepsAbort(t *testing.T) {
	tel := setup(t, telemetry.Config{Service: "coordinator"})
	if _, ok := tel.Store(plain{}).(core.Aborter); ok {
		t.Error("a store that cannot abort became one that can")
	}
	inner := &aborting{}
	wrapped, ok := tel.Store(inner).(core.Aborter)
	if !ok {
		t.Fatal("Abort was lost")
	}
	tests, err := wrapped.Abort(t.Context(), "7")
	if err != nil || len(tests) != 1 || inner.aborted != "7" {
		t.Fatalf("tests = %+v, %v; aborted %q", tests, err, inner.aborted)
	}
}

func TestInstrumentLeavesMetricsOut(t *testing.T) {
	tel := setup(t, telemetry.Config{Service: "coordinator"})
	handler := tel.Instrument(http.NotFoundHandler())
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("public /metrics: status %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	tel.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(rec.Body.String(), "flakefleet_http_requests_total") {
		t.Error("the request was not counted")
	}
}
