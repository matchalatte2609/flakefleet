package telemetry

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// propagator carries traces between processes as W3C traceparent.
var propagator = propagation.TraceContext{}

const scope = "github.com/matchalatte2609/flakefleet/internal/telemetry"

// Config says what a process is called and where its traces go.
type Config struct {
	// Service names the program, as in "flakefleet-worker".
	Service string
	// Instance tells processes of one service apart, such as a worker ID. It
	// may be empty.
	Instance string
	// Endpoint is an OTLP gRPC receiver, as host:port or a URL. A host:port is
	// reached without TLS. With no endpoint, spans are not recorded, but the
	// trace context of a request is still passed on.
	Endpoint string
	// Exporter, if set, receives each span as it ends and Endpoint is ignored.
	// It is meant for tests.
	Exporter sdktrace.SpanExporter
}

// Telemetry holds the tracer and the metrics of one process. It is safe for
// concurrent use.
type Telemetry struct {
	provider trace.TracerProvider
	tracer   trace.Tracer
	shutdown func(context.Context) error
	registry *prometheus.Registry
	metrics  metrics
}

// New sets up tracing and metrics. It does not wait for the endpoint to be
// reachable.
func New(ctx context.Context, config Config) (*Telemetry, error) {
	t := &Telemetry{
		provider: noop.NewTracerProvider(),
		shutdown: func(context.Context) error { return nil },
		registry: prometheus.NewRegistry(),
	}

	var export sdktrace.TracerProviderOption
	switch {
	case config.Exporter != nil:
		export = sdktrace.WithSyncer(config.Exporter)
	case config.Endpoint != "":
		var options []otlptracegrpc.Option
		// WithEndpointURL parses at once and complains, so only give it a URL.
		if strings.Contains(config.Endpoint, "://") {
			options = append(options, otlptracegrpc.WithEndpointURL(config.Endpoint))
		} else {
			options = append(options, otlptracegrpc.WithEndpoint(config.Endpoint), otlptracegrpc.WithInsecure())
		}
		exporter, err := otlptracegrpc.New(ctx, options...)
		if err != nil {
			return nil, fmt.Errorf("trace exporter: %w", err)
		}
		export = sdktrace.WithBatcher(exporter)
	}
	if export != nil {
		attributes := []attribute.KeyValue{attribute.String("service.name", config.Service)}
		if config.Instance != "" {
			attributes = append(attributes, attribute.String("service.instance.id", config.Instance))
		}
		res, err := resource.Merge(resource.Default(), resource.NewSchemaless(attributes...))
		if err != nil {
			return nil, fmt.Errorf("trace resource: %w", err)
		}
		provider := sdktrace.NewTracerProvider(export, sdktrace.WithResource(res))
		t.provider, t.shutdown = provider, provider.Shutdown
	}
	t.tracer = t.provider.Tracer(scope)

	t.metrics = newMetrics()
	t.registry.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	t.registry.MustRegister(t.metrics.all()...)
	return t, nil
}

// Shutdown sends the spans that are still waiting and stops tracing. Call it
// once the servers have stopped, with a context that limits the wait.
func (t *Telemetry) Shutdown(ctx context.Context) error {
	return t.shutdown(ctx)
}

// end ends a span, marking it failed if err is not nil. The message of err is
// left out, since it can quote what the database or a test said.
func end(span trace.Span, err error) {
	if err != nil {
		span.SetStatus(codes.Error, "failed")
	}
	span.End()
}

func since(start time.Time) float64 { return time.Since(start).Seconds() }
