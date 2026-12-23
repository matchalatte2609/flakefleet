// Command worker claims test shards from a coordinator and runs them.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/telemetry"
	"github.com/matchalatte2609/flakefleet/internal/worker"
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("worker stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	host, err := os.Hostname()
	if err != nil {
		host = "worker"
	}
	coordinator := flag.String("coordinator", "127.0.0.1:7070", "gRPC address of the coordinator")
	id := flag.String("id", fmt.Sprintf("%s-%d", host, os.Getpid()), "name of this worker")
	parallel := flag.Int("parallel", 1, "how many tests to run at once")
	otlp := flag.String("otlp", "", "OTLP gRPC receiver for traces, as host:port or URL; none by default")
	metrics := flag.String("metrics", "", "address to serve GET /metrics on, such as 127.0.0.1:9100; none by default")
	flag.Parse()

	tel, err := telemetry.New(ctx,
		telemetry.Config{Service: "flakefleet-worker", Instance: *id, Endpoint: *otlp})
	if err != nil {
		return err
	}
	// Runs after the worker has stopped, when ctx has already ended.
	defer func() {
		flush, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := tel.Shutdown(flush); err != nil {
			slog.Warn("send the last traces", "error", err)
		}
	}()

	if *metrics != "" {
		listener, err := net.Listen("tcp", *metrics)
		if err != nil {
			return err
		}
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", tel.MetricsHandler())
		server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		go func() {
			if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
				slog.Error("metrics server stopped", "error", err)
			}
		}()
		defer func() { _ = server.Close() }()
		slog.Info("serving metrics", "address", listener.Addr().String())
	}

	conn, err := grpc.NewClient(*coordinator,
		grpc.WithTransportCredentials(insecure.NewCredentials()), tel.DialOption())
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = conn.Close() }()

	slog.Info("working", "id", *id, "coordinator", *coordinator, "parallel", *parallel)
	w := &worker.Worker{
		ID:         core.WorkerID(*id),
		Client:     pb.NewCoordinatorServiceClient(conn),
		Runner:     tel.Runner(worker.ProcessRunner{}),
		Clock:      core.SystemClock{},
		RetryDelay: time.Second,
		Parallel:   *parallel,
	}
	w.Run(ctx)
	return nil
}
