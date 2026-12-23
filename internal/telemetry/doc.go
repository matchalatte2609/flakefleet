// Package telemetry provides metrics and traces.
//
// A process builds one Telemetry and wraps what it already has:
//
//	Coordinator:
//		tel, err := telemetry.New(ctx, telemetry.Config{Service: "flakefleet-coordinator", Endpoint: endpoint})
//		defer tel.Shutdown(ctx)
//		runs = tel.Store(runs)                           // before rpc.NewServer and httpapi.NewHandler
//		grpcServer := grpc.NewServer(tel.ServerOption())
//		handler = tel.HTTP(handler)                      // adds GET /metrics
//		// or, on a public port: tel.Instrument(handler), and tel.MetricsHandler() on a private one
//
//	Worker:
//		tel, err := telemetry.New(ctx, telemetry.Config{Service: "flakefleet-worker", Instance: id, Endpoint: endpoint})
//		defer tel.Shutdown(ctx)
//		conn, err := grpc.NewClient(address, credentials, tel.DialOption())
//		runner := tel.Runner(worker.ProcessRunner{})
//
// The trace of a run starts at the HTTP request that submits it. httpapi puts
// its traceparent in core.RunSpec, the workers take it from their shards, and
// the gRPC options carry it back with each report.
//
// Test output and error messages are never put into spans or metric labels, and
// every label takes values from a small fixed set.
package telemetry
