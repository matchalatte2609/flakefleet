package telemetry_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
	"github.com/matchalatte2609/flakefleet/internal/telemetry"
)

// With no endpoint a caller's trace context still reaches the run.
func TestNoEndpointStillPassesTheTraceOn(t *testing.T) {
	tel := setup(t, telemetry.Config{Service: "coordinator"})
	store := fake.NewStore(core.SystemClock{}, nil)
	api := tel.HTTP(httpapi.NewHandler(store, map[string]httpapi.Suite{
		"one": {Binary: core.Binary{Hash: "h"}, Tests: []core.Test{{Name: "TestA"}}},
	}, 0))

	const parent = "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"
	request := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(`{"suite":"one"}`))
	request.Header.Set("traceparent", parent)
	api.ServeHTTP(httptest.NewRecorder(), request)

	shard, _, err := store.Claim(t.Context(), "w1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if shard.TraceParent != parent {
		t.Errorf("TraceParent = %q, want %q", shard.TraceParent, parent)
	}
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Error(err)
	}
}

// Creating a Telemetry with an endpoint does not wait for anything to listen.
func TestEndpointNeedNotBeUp(t *testing.T) {
	for _, endpoint := range []string{"127.0.0.1:7499", "http://127.0.0.1:7499"} {
		tel := setup(t, telemetry.Config{Service: "coordinator", Endpoint: endpoint})
		if err := tel.Shutdown(t.Context()); err != nil {
			t.Errorf("%s: %v", endpoint, err)
		}
	}
}

// What a client sends does not become a metric label.
func TestHTTPLabelsAreBounded(t *testing.T) {
	tel := setup(t, telemetry.Config{Service: "coordinator"})
	store := fake.NewStore(core.SystemClock{}, nil)
	server := httptest.NewServer(tel.HTTP(httpapi.NewHandler(store, nil, 0, httpapi.WithEvents(fake.NewEvents()))))
	defer server.Close()

	for _, request := range [][2]string{
		{"BREW", "/api/runs"}, {"GET", "/no/such/path-4711"}, {"GET", "/api/runs/4711"}, {"GET", "/api/runs/4711/timeline"},
	} {
		req, err := http.NewRequestWithContext(t.Context(), request[0], server.URL+request[1], nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
	resp, err := server.Client().Get(server.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"4711", "BREW"} {
		if strings.Contains(string(body), leaked) {
			t.Errorf("metrics hold %q:\n%s", leaked, body)
		}
	}
	for _, want := range []string{`route="/api/runs/{id}"`, `route="/api/runs/{id}/timeline"`, `route="other"`, `method="OTHER"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("metrics lack %s:\n%s", want, body)
		}
	}
}
