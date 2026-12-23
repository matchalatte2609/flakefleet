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
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/flake"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
	"github.com/matchalatte2609/flakefleet/internal/rpc"
	"github.com/matchalatte2609/flakefleet/internal/sched"
	"github.com/matchalatte2609/flakefleet/internal/store"
	"github.com/matchalatte2609/flakefleet/internal/telemetry"
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

// expiryInterval is how often expired leases are looked for.
const expiryInterval = time.Second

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
	otlp := flag.String("otlp", "", "OTLP gRPC receiver for traces, as host:port or URL; none by default")
	order := flag.String("order", "longest", "how a run is scheduled: longest known test first, or arrival order")
	web := flag.String("web", "", "directory of the built web page to serve, such as web/dist; none by default")
	demo := flag.Bool("demo", false, "limit each visitor to one run at a time and each run to 60 s, and let them kill its workers")
	metrics := flag.String("metrics", "", "address to serve GET /metrics on, such as 127.0.0.1:9090; none by default")
	var proxies []netip.Prefix
	flag.Func("trusted-proxy", "CIDR of the reverse proxy whose X-Forwarded-For names the visitor (repeatable)",
		func(v string) error {
			prefix, err := netip.ParsePrefix(v)
			proxies = append(proxies, prefix)
			return err
		})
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
	var options []httpapi.Option
	if len(paths) == 0 {
		return errors.New("give at least one -suite name=path")
	}
	if *web != "" {
		if _, err := os.Stat(filepath.Join(*web, "index.html")); err != nil {
			return fmt.Errorf("-web: %w (build the page with npm run build)", err)
		}
		options = append(options, httpapi.WithWeb(os.DirFS(*web)))
	}

	switch *order {
	case "longest":
		options = append(options, httpapi.WithSharder(sched.LongestFirst))
	case "arrival":
		// The API's default keeps the suite's order.
	default:
		return fmt.Errorf("-order must be longest or arrival, not %q", *order)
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

	tel, err := telemetry.New(ctx, telemetry.Config{Service: "flakefleet-coordinator", Endpoint: *otlp})
	if err != nil {
		return err
	}
	// Deferred first, so that it runs once everything that makes spans has stopped.
	defer func() {
		flush, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := tel.Shutdown(flush); err != nil {
			slog.Warn("send the last traces", "error", err)
		}
	}()

	clock := core.SystemClock{}
	if *database == "" {
		*database = os.Getenv("FLAKEFLEET_DATABASE_URL")
	}
	stored, closeStore, err := openStore(ctx, *database, clock, flake.History{})
	if err != nil {
		return err
	}
	defer closeStore()
	runs := tel.Store(stored)

	grpcListener, err := net.Listen("tcp", *grpcAddr)
	if err != nil {
		return err
	}
	httpListener, err := net.Listen("tcp", *httpAddr)
	if err != nil {
		return err
	}
	events := httpapi.NewEvents(0)
	grpcServer := grpc.NewServer(tel.ServerOption())
	coordinator := rpc.NewServer(runs, events, clock,
		rpc.Config{LeaseTTL: 15 * time.Second, RetryAfter: 500 * time.Millisecond})
	pb.RegisterCoordinatorServiceServer(grpcServer, coordinator)
	options = append(options, httpapi.WithEvents(events), httpapi.WithShutdown(ctx))
	if *demo {
		// The rpc server, not the store: it publishes what an abort changes in order.
		options = append(options, httpapi.WithLimits(httpapi.Limits{Aborter: coordinator, TrustedProxies: proxies}),
			httpapi.WithKill(coordinator))
	}
	stopMetrics, err := tel.ServeMetrics(*metrics)
	if err != nil {
		return err
	}
	defer stopMetrics()
	httpServer := &http.Server{
		Handler:           tel.Instrument(httpapi.NewHandler(runs, suites, core.DefaultRerunBudget, options...)),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Stopped and waited for before the store is closed.
	expiryCtx, stopExpiry := context.WithCancel(ctx)
	var expiry sync.WaitGroup
	defer expiry.Wait()
	defer stopExpiry()
	expiry.Go(func() { expireLeases(expiryCtx, coordinator, clock) })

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

// expireLeases takes back the leases of workers that stopped sending heartbeats,
// until ctx ends.
func expireLeases(ctx context.Context, server *rpc.Server, clock core.Clock) {
	for {
		select {
		case <-clock.After(expiryInterval):
		case <-ctx.Done():
			return
		}
		if err := server.ExpireLeases(ctx); err != nil && ctx.Err() == nil {
			slog.Error("could not expire leases", "error", err)
		}
	}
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
