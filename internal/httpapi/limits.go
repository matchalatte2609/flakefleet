package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// The defaults of Limits.
const (
	DefaultTimeLimit = 60 * time.Second
	DefaultMaxRuns   = 4
)

const (
	// abortRetry is how long after a failed Abort the next one is tried.
	abortRetry = time.Second
	// storeTimeout bounds the store calls that no request is waiting for.
	storeTimeout = 10 * time.Second
)

// Limits are the limits of the public demo. Visitors can only run the suites the
// handler was given, which is true with or without them.
//
// The limits are kept in memory. A run left unfinished by an earlier process is
// not counted and has no time limit.
type Limits struct {
	// Aborter ends a run that reaches the time limit. It is required, and must
	// work on the same runs as the core.Runs of the handler.
	Aborter core.Aborter
	// TimeLimit is how long after its creation a run is ended, whether its
	// tests are running or still waiting. Zero means DefaultTimeLimit.
	TimeLimit time.Duration
	// MaxRuns is how many runs may be waiting or running at once, over all
	// visitors. Zero means DefaultMaxRuns.
	MaxRuns int
	// TrustedProxies holds the addresses of the reverse proxy in front of the
	// coordinator. See WithLimits.
	TrustedProxies []netip.Prefix
}

// WithLimits turns on the limits of the public demo: one unfinished run at a
// time for each visitor, at most MaxRuns unfinished runs in all, and a time
// limit on each run. It needs WithEvents, to tell the page about the tests that
// the time limit ended, and uses the clock of WithClock. NewHandler panics if
// the Aborter or the events are missing.
//
// A visitor is the address the request comes from, with an IPv6 address cut to
// its /64, which one host usually has to itself. No cookie is used, since a
// visitor can throw it away. X-Forwarded-For is read only if the request comes
// from an address in TrustedProxies, and then only its last entry, which is the
// one that proxy added: anything before it was sent by the client. So there must
// be exactly one proxy in the way, it must append to the header or replace it,
// and nothing but the proxy should have an address in TrustedProxies.
func WithLimits(limits Limits) Option {
	return func(a *api) {
		if limits.TimeLimit <= 0 {
			limits.TimeLimit = DefaultTimeLimit
		}
		if limits.MaxRuns <= 0 {
			limits.MaxRuns = DefaultMaxRuns
		}
		a.limiter = &limiter{Limits: limits, active: map[string]activeRun{}}
	}
}

// limiter tracks the runs that count against the limits.
type limiter struct {
	Limits

	// mu is held while a run is created, so that two requests cannot both take
	// the last place.
	mu sync.Mutex
	// active holds the unfinished run of each visitor. A run that has finished
	// is taken out when the next one is asked for.
	active map[string]activeRun
}

type activeRun struct {
	id core.RunID
	// finished stops the run's timer.
	finished chan struct{}
}

// refusal is why the limits did not let a run be created.
type refusal struct {
	code    int
	message string
	// runID is the visitor's own unfinished run.
	runID core.RunID
}

func (r *refusal) Error() string { return r.message }

// Refused is the body of a POST /api/runs that the limits turned down, with
// status 429 for a visitor who has a run going, or 503 when too many runs are.
type Refused struct {
	Error string `json:"error"`
	// RunID is the visitor's unfinished run.
	RunID core.RunID `json:"run_id,omitempty"`
}

// admit calls create if the limits leave room for a run by the sender of r, and
// starts the run's time limit. A refusal is returned as a *refusal.
func (a *api) admit(r *http.Request, create func(context.Context) (core.Run, error)) (core.Run, error) {
	l := a.limiter
	if l == nil {
		return create(r.Context())
	}
	visitor := l.visitor(r)

	l.mu.Lock()
	defer l.mu.Unlock()
	for who, active := range l.active {
		if a.finished(r.Context(), active.id) {
			close(active.finished)
			delete(l.active, who)
		}
	}
	if active, ok := l.active[visitor]; ok {
		return core.Run{}, &refusal{
			code:    http.StatusTooManyRequests,
			message: "you already have a run going; wait for it to finish",
			runID:   active.id,
		}
	}
	if len(l.active) >= l.MaxRuns {
		return core.Run{}, &refusal{
			code:    http.StatusServiceUnavailable,
			message: "the demo is busy; try again in a minute",
		}
	}

	// A client that hangs up must not leave a run behind that was stored but
	// is not known here, and so has no limit.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), storeTimeout)
	defer cancel()
	run, err := create(ctx)
	if err != nil {
		return core.Run{}, err
	}
	finished := make(chan struct{})
	l.active[visitor] = activeRun{id: run.ID, finished: finished}
	// Asked for here, so that the time limit starts before the answer is sent.
	go a.limitTime(run.ID, a.clock.After(l.TimeLimit), finished)
	return run, nil
}

// finished reports whether every test of a run has a final state. A run that
// cannot be read counts as unfinished.
func (a *api) finished(ctx context.Context, id core.RunID) bool {
	tests, err := a.runs.Tests(ctx, id)
	if errors.Is(err, core.ErrNotFound) {
		return true
	}
	if err != nil {
		slog.Warn("check whether a run has finished", "run", id, "error", err)
		return false
	}
	return !slices.ContainsFunc(tests, func(t core.TestStatus) bool { return !t.State.Final() })
}

// limitTime aborts the run once expired fires, and publishes what that did.
func (a *api) limitTime(id core.RunID, expired <-chan time.Time, finished <-chan struct{}) {
	for {
		select {
		case <-expired:
		case <-finished:
			return
		case <-a.shutdown.Done():
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
		tests, err := a.limiter.Aborter.Abort(ctx, id)
		if err == nil {
			events := make([]core.Event, len(tests))
			for i, t := range tests {
				events[i] = core.Event{RunID: id, TestID: t.ID, State: t.State, Worker: t.Worker, At: a.clock.Now()}
			}
			a.events.Publish(ctx, events...)
		}
		cancel()
		if err == nil || errors.Is(err, core.ErrNotFound) {
			return
		}
		slog.Error("could not end a run at its time limit", "run", id, "error", err)
		expired = a.clock.After(abortRetry)
	}
}

// visitor names who sent r. See WithLimits.
func (l *limiter) visitor(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	address, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	address = address.Unmap()
	if slices.ContainsFunc(l.TrustedProxies, func(p netip.Prefix) bool { return p.Contains(address) }) {
		// A proxy may append a second header line rather than extend the first.
		lines := r.Header.Values("X-Forwarded-For")
		if len(lines) > 0 {
			entries := strings.Split(lines[len(lines)-1], ",")
			if client, err := netip.ParseAddr(strings.TrimSpace(entries[len(entries)-1])); err == nil {
				address = client.Unmap()
			}
		}
	}
	if address.Is6() {
		if prefix, err := address.WithZone("").Prefix(64); err == nil {
			return prefix.String()
		}
	}
	return address.String()
}
