// Command coordinator hands test shards to workers and serves the JSON API.
// Runs are kept in PostgreSQL. Without a database they are kept in memory and
// lost when it stops.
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

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
	"github.com/matchalatte2609/flakefleet/internal/rpc"
	"github.com/matchalatte2609/flakefleet/internal/store"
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
	// The environment variable keeps a password out of the process list.
	database := flag.String("database", "",
		"PostgreSQL URL; defaults to $FLAKEFLEET_DATABASE_URL, and with neither, runs are kept in memory")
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
	detector := core.DetectorFunc(
		func(current, _ []core.Outcome, budget int) core.TestState { return core.Decide(current, budget) })
	if *database == "" {
		*database = os.Getenv("FLAKEFLEET_DATABASE_URL")
	}
	runs, closeStore, err := openStore(ctx, *database, clock, detector)
	if err != nil {
		return err
	}
	defer closeStore()

	grpcListener, err := net.Listen("tcp", *grpcAddr)
	if err != nil {
		return err
	}
	httpListener, err := net.Listen("tcp", *httpAddr)
	if err != nil {
		return err
	}
	events := fake.NewEvents()
	grpcServer := grpc.NewServer()
	pb.RegisterCoordinatorServiceServer(grpcServer, rpc.NewServer(runs, events, clock,
		rpc.Config{LeaseTTL: 15 * time.Second, RetryAfter: 500 * time.Millisecond}))
	httpServer := &http.Server{
		Handler: httpapi.NewHandler(runs, suites, core.DefaultRerunBudget,
			httpapi.WithEvents(events), httpapi.WithShutdown(ctx)),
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

// openStore returns the PostgreSQL store at url, or one in memory if url is
// empty. The caller calls the returned function when done with the store.
func openStore(ctx context.Context, url string, clock core.Clock, detector core.Detector) (core.Store, func(), error) {
	if url == "" {
		slog.Warn("no database given, so runs are lost when the coordinator stops")
		return fake.NewStore(clock, detector), func() {}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, nil, fmt.Errorf("database: %w", err)
	}
	if err := store.Migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, nil, fmt.Errorf("database: %w", err)
	}
	return store.New(pool, clock, detector), pool.Close, nil
}
