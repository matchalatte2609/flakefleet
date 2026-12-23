// Command fakeserver serves the JSON API and event stream on made-up data, so
// that the run page can be used with no coordinator and no workers.
//
//	go run ./internal/httpapi/fakeserver
//
// POST /fake/restart acts as a coordinator restart with a durable store: open
// streams end, event numbers start over, and the runs stay.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
)

const rerunBudget = 2

// server is one pretend coordinator process over a store that outlives it.
type server struct {
	ctx    context.Context
	store  *fake.Store
	suites map[string]httpapi.Suite

	mu      sync.Mutex
	events  core.Events
	handler http.Handler
	stop    context.CancelFunc
}

// restart replaces everything that a coordinator restart would lose.
func (s *server) restart() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil {
		s.stop()
	}
	ctx, stop := context.WithCancel(s.ctx)
	s.stop = stop
	s.events = fake.NewEvents()
	s.handler = httpapi.NewHandler(s.store, s.suites, rerunBudget,
		httpapi.WithEvents(s.events), httpapi.WithShutdown(ctx))
}

func (s *server) current() (http.Handler, core.Events) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.handler, s.events
}

// work claims shards and makes up their results, like a worker would.
func (s *server) work(id core.WorkerID, pace time.Duration) {
	wait := func(d time.Duration) bool {
		select {
		case <-time.After(d):
			return true
		case <-s.ctx.Done():
			return false
		}
	}
	publish := func(events ...core.Event) {
		_, to := s.current()
		to.Publish(s.ctx, events...)
	}
	for {
		shard, lease, err := s.store.Claim(s.ctx, id, time.Hour)
		if err != nil {
			if !wait(100 * time.Millisecond) {
				return
			}
			continue
		}
		events := make([]core.Event, len(shard.Tests))
		for i, t := range shard.Tests {
			events[i] = core.Event{RunID: shard.RunID, TestID: t.ID, State: core.StateLeased, Worker: id, At: time.Now()}
		}
		publish(events...)

		for _, t := range shard.Tests {
			// Between half and one and a half times pace, the same for every run.
			h := fnv.New32a()
			_, _ = h.Write([]byte(t.Name))
			takes := pace/2 + pace*time.Duration(h.Sum32()%100)/100
			if !wait(takes) {
				return
			}
			outcome, err := s.outcome(t)
			if err != nil {
				slog.Error("fake worker", "error", err)
				return
			}
			recorded, err := s.store.Record(s.ctx, lease, []core.Result{{TestID: t.ID, Outcome: outcome, Duration: takes}})
			if err != nil {
				slog.Error("fake worker", "error", err)
				return
			}
			publish(core.Event{RunID: recorded[0].RunID, TestID: t.ID, State: recorded[0].State, Worker: id, At: time.Now()})
		}
	}
}

// outcome picks how a test ends from its name.
func (s *server) outcome(t core.Test) (core.Outcome, error) {
	switch {
	case strings.HasPrefix(t.Name, "TestBroken"):
		return core.OutcomeFailed, nil
	case strings.HasPrefix(t.Name, "TestHang"):
		return core.OutcomeTimedOut, nil
	case strings.HasPrefix(t.Name, "TestFlaky"):
		earlier, err := s.store.Executions(s.ctx, t.ID)
		if len(earlier) == 0 {
			return core.OutcomeFailed, err
		}
		return core.OutcomePassed, err
	default:
		return core.OutcomePassed, nil
	}
}

func demoSuite(n int) httpapi.Suite {
	suite := httpapi.Suite{Binary: core.Binary{Path: "demo.test", Hash: "demo"}}
	for i := range n {
		kind := "Passes"
		switch {
		case i%17 == 5:
			kind = "Flaky"
		case i%29 == 11:
			kind = "Broken"
		case i%31 == 23:
			kind = "Hang"
		}
		suite.Tests = append(suite.Tests, core.Test{Name: fmt.Sprintf("Test%s%03d", kind, i+1), Timeout: time.Second})
	}
	return suite
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("fake server stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	addr := flag.String("addr", "127.0.0.1:18471", "address to listen on")
	workers := flag.Int("workers", 4, "number of pretend workers")
	pace := flag.Duration("pace", 600*time.Millisecond, "typical time of one test")
	tests := flag.Int("tests", 60, "number of tests in the demo suite")
	dist := flag.String("dist", "", "also serve a built run page from this directory (web/dist)")
	flag.Parse()

	s := &server{
		ctx: ctx,
		store: fake.NewStore(core.SystemClock{}, core.DetectorFunc(
			func(current, _ []core.Outcome, budget int) core.TestState { return core.Decide(current, budget) })),
		suites: map[string]httpapi.Suite{"demo": demoSuite(*tests)},
	}
	s.restart()
	for i := range *workers {
		go s.work(core.WorkerID(fmt.Sprintf("fake-%d", i+1)), *pace)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		handler, _ := s.current()
		handler.ServeHTTP(w, r)
	})
	mux.HandleFunc("POST /fake/restart", func(w http.ResponseWriter, _ *http.Request) {
		s.restart()
		w.WriteHeader(http.StatusNoContent)
	})
	if *dist != "" {
		mux.Handle("/", http.FileServer(http.Dir(*dist)))
	}

	httpServer := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	failed := make(chan error, 1)
	go func() { failed <- httpServer.ListenAndServe() }()
	slog.Info("fake server", "http", *addr)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := httpServer.Shutdown(shutdownCtx)
	if served := <-failed; !errors.Is(served, http.ErrServerClosed) {
		err = errors.Join(err, served)
	}
	return err
}
