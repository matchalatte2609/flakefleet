package telemetry_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
	"github.com/matchalatte2609/flakefleet/internal/rpc"
	"github.com/matchalatte2609/flakefleet/internal/telemetry"
	"github.com/matchalatte2609/flakefleet/internal/worker"
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

// secret is printed by the test that the worker runs. It must not be exported.
const secret = "output-that-must-not-leak"

// TestSubject is what the worker runs, out of this very test binary.
func TestSubject(t *testing.T) { t.Log(secret) }

func setup(t *testing.T, config telemetry.Config) *telemetry.Telemetry {
	t.Helper()
	tel, err := telemetry.New(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	return tel
}

// One trace covers a test from submit to result, across the coordinator and a
// worker that share nothing but the gRPC connection.
func TestOneTraceFromSubmitToResult(t *testing.T) {
	exported := tracetest.NewInMemoryExporter()
	coordinator := setup(t, telemetry.Config{Service: "coordinator", Exporter: exported})
	workerSide := setup(t, telemetry.Config{Service: "worker", Instance: "w1", Exporter: exported})

	clock := core.SystemClock{}
	runs := coordinator.Store(fake.NewStore(clock, core.DetectorFunc(
		func(current, _ []core.Outcome, budget int) core.TestState { return core.Decide(current, budget) })))
	events := fake.NewEvents()

	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(coordinator.ServerOption())
	pb.RegisterCoordinatorServiceServer(server, rpc.NewServer(runs, events, clock,
		rpc.Config{LeaseTTL: time.Minute, RetryAfter: 10 * time.Millisecond}))
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	defer server.Stop()

	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	hash, err := core.HashFile(path)
	if err != nil {
		t.Fatal(err)
	}
	api := coordinator.HTTP(httpapi.NewHandler(runs, map[string]httpapi.Suite{"one": {
		Binary: core.Binary{Path: path, Hash: hash},
		Tests:  []core.Test{{Name: "TestSubject", Timeout: time.Minute}},
	}}, core.DefaultRerunBudget, httpapi.WithEvents(events)))

	submitted := httptest.NewRecorder()
	api.ServeHTTP(submitted, httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(`{"suite":"one"}`)))
	var run httpapi.Run
	if err := json.Unmarshal(submitted.Body.Bytes(), &run); err != nil || submitted.Code != http.StatusCreated {
		t.Fatalf("submit: status %d, %v: %s", submitted.Code, err, submitted.Body)
	}

	conn, err := grpc.NewClient("passthrough:///coordinator",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()), workerSide.DialOption())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	watching, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	changes, err := events.Subscribe(watching, run.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	working, stop := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		(&worker.Worker{
			ID: "w1", Client: pb.NewCoordinatorServiceClient(conn),
			Runner: workerSide.Runner(worker.ProcessRunner{}), Clock: clock, RetryDelay: 10 * time.Millisecond,
		}).Run(working)
	}()
	var final core.TestState
	for !final.Final() {
		change, open := <-changes
		if !open {
			t.Fatal("the test did not finish")
		}
		final = change.State
	}
	// Both ends have ended their spans once these return.
	server.GracefulStop()
	stop()
	<-stopped
	if final != core.StatePassed {
		t.Fatalf("state = %s", final)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}

	spans := exported.GetSpans()
	byID := map[trace.SpanID]tracetest.SpanStub{}
	byName := map[string]tracetest.SpanStub{}
	for _, span := range spans {
		byID[span.SpanContext.SpanID()] = span
		byName[span.Name] = span
		text, err := json.Marshal([]any{span.Attributes, span.Events, span.Status})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(text), secret) {
			t.Errorf("span %q holds test output: %s", span.Name, text)
		}
	}
	submit, ok := byName["HTTP POST /api/runs"]
	if !ok || submit.Parent.IsValid() {
		t.Fatalf("no root submit span among %v", names(spans))
	}
	for _, name := range []string{"store.create_run", "store.claim", "test.run", "store.record"} {
		span, ok := byName[name]
		if !ok {
			t.Errorf("no span %q among %v", name, names(spans))
			continue
		}
		if span.SpanContext.TraceID() != submit.SpanContext.TraceID() {
			t.Errorf("span %q is in another trace", name)
		}
		// Every one of them descends from the submit.
		for span.SpanContext.SpanID() != submit.SpanContext.SpanID() {
			parent, ok := byID[span.Parent.SpanID()]
			if !ok {
				t.Errorf("span %q does not descend from the submit: %q has no parent", name, span.Name)
				break
			}
			span = parent
		}
	}
	// The result came back over gRPC: the server's span has the client's as parent.
	report := byID[byName["store.record"].Parent.SpanID()]
	if report.SpanKind != trace.SpanKindServer || byID[report.Parent.SpanID()].SpanKind != trace.SpanKindClient {
		t.Errorf("record is not under a gRPC server and client span: %v", names(spans))
	}
	for _, span := range spans {
		if strings.Contains(span.Name, "Claim") || strings.Contains(span.Name, "Heartbeat") {
			t.Errorf("polling call %q was traced", span.Name)
		}
	}

	for who, tel := range map[string]*telemetry.Telemetry{"coordinator": coordinator, "worker": workerSide} {
		body := scrape(tel.MetricsHandler())
		if strings.Contains(body, secret) || strings.Contains(body, "TestSubject") {
			t.Errorf("%s metrics hold test names or output", who)
		}
		want := []string{`flakefleet_test_duration_seconds_count{outcome="PASSED"} 1`, "flakefleet_tests_running 0"}
		if who == "coordinator" {
			want = []string{
				"flakefleet_runs_created_total 1", "flakefleet_tests_created_total 1", "flakefleet_shards_claimed_total 1",
				`flakefleet_results_total{outcome="PASSED",receipt="RECORDED"} 1`,
				`flakefleet_tests_finished_total{state="PASSED"} 1`,
				`flakefleet_http_requests_total{code="201",method="POST",route="/api/runs"} 1`,
				`operation="record",result="ok"`,
			}
		}
		for _, line := range want {
			if !strings.Contains(body, line) {
				t.Errorf("%s metrics lack %s:\n%s", who, line, body)
			}
		}
		if err := tel.Shutdown(t.Context()); err != nil {
			t.Errorf("%s shutdown: %v", who, err)
		}
	}
}

func names(spans tracetest.SpanStubs) []string {
	var out []string
	for _, span := range spans {
		out = append(out, span.Name)
	}
	return out
}

func scrape(handler http.Handler) string {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec.Body.String()
}
