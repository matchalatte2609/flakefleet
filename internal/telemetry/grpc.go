package telemetry

import (
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc/filters"
	"google.golang.org/grpc"
)

// ServerOption traces the calls a gRPC server answers.
func (t *Telemetry) ServerOption() grpc.ServerOption {
	return grpc.StatsHandler(otelgrpc.NewServerHandler(t.grpcOptions()...))
}

// DialOption traces the calls a gRPC client makes, and sends the trace of their
// context with them.
func (t *Telemetry) DialOption() grpc.DialOption {
	return grpc.WithStatsHandler(otelgrpc.NewClientHandler(t.grpcOptions()...))
}

// Message events stay off, which is the default: a report holds test output.
// Claim and Heartbeat are not traced, since workers call them all the time.
func (t *Telemetry) grpcOptions() []otelgrpc.Option {
	return []otelgrpc.Option{
		otelgrpc.WithTracerProvider(t.provider),
		otelgrpc.WithPropagators(propagator),
		otelgrpc.WithFilter(filters.Not(filters.Any(filters.MethodName("Claim"), filters.MethodName("Heartbeat")))),
	}
}
