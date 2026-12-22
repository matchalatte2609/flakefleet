// Command coordinator hands test shards to workers and serves the JSON API.
// Everything is kept in memory for now.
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
	"strings"
	"syscall"
	"time"

	"google.golang.org/grpc"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
	"github.com/matchalatte2609/flakefleet/internal/rpc"
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("coordinator stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	// Neither port has authentication, so both listen on this machine only by default.
	grpcAddr := flag.String("grpc", "127.0.0.1:7070", "address that workers call")
	httpAddr := flag.String("http", "127.0.0.1:8080", "address of the JSON API")
	timeout := flag.Duration("test-timeout", 30*time.Second, "time limit of one test")
	paths := map[string]string{}
	flag.Func("suite", "name=path of a compiled test binary (repeatable)", func(v string) error {
		name, path, ok := strings.Cut(v, "=")
		if !ok || name == "" || path == "" {
			return fmt.Errorf("want name=path, got %q", v)
		}
		paths[name] = path
		return nil
	})
	flag.Parse()
	if len(paths) == 0 {
		return errors.New("give at least one -suite name=path")
	}

	suites := map[string]httpapi.Suite{}
	for name, path := range paths {
		suite, err := loadSuite(ctx, path, *timeout)
		if err != nil {
			return fmt.Errorf("suite %q: %w", name, err)
		}
		suites[name] = suite
		slog.Info("loaded suite", "name", name, "tests", len(suite.Tests))
	}

	clock := core.SystemClock{}
	store := fake.NewStore(clock, core.DetectorFunc(
		func(current, _ []core.Outcome, budget int) core.TestState { return core.Decide(current, budget) }))

	grpcListener, err := net.Listen("tcp", *grpcAddr)
	if err != nil {
		return err
	}
	httpListener, err := net.Listen("tcp", *httpAddr)
	if err != nil {
		return err
	}
	grpcServer := grpc.NewServer()
	pb.RegisterCoordinatorServiceServer(grpcServer, rpc.NewServer(store, fake.NewEvents(), clock,
		rpc.Config{LeaseTTL: 15 * time.Second, RetryAfter: 500 * time.Millisecond}))
	httpServer := &http.Server{
		Handler:           httpapi.NewHandler(store, suites, core.DefaultRerunBudget),
		ReadHeaderTimeout: 5 * time.Second,
	}

	failed := make(chan error, 2)
	go func() { failed <- grpcServer.Serve(grpcListener) }()
	go func() { failed <- httpServer.Serve(httpListener) }()
	slog.Info("listening", "grpc", grpcListener.Addr().String(), "http", httpListener.Addr().String())

	select {
	case err = <-failed:
	case <-ctx.Done():
		err = nil
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	grpcServer.Stop()
	return errors.Join(err, httpServer.Shutdown(shutdownCtx))
}
