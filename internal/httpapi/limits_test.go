package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
)

// stubAborter is a fake store whose Abort shows in Tests.
type stubAborter struct {
	*fake.Store

	mu      sync.Mutex
	aborted map[core.RunID]bool
	// failures is how many calls to Abort fail before one works.
	failures int
	calls    chan core.RunID
}

func newStubAborter() *stubAborter {
	return &stubAborter{
		Store: fake.NewStore(core.SystemClock{}, core.DetectorFunc(
			func(current, _ []core.Outcome, budget int) core.TestState { return core.Decide(current, budget) })),
		aborted: map[core.RunID]bool{},
		calls:   make(chan core.RunID, 100),
	}
}

func (s *stubAborter) Tests(ctx context.Context, id core.RunID) ([]core.TestStatus, error) {
	tests, err := s.Store.Tests(ctx, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range tests {
		if s.aborted[id] && !tests[i].State.Final() {
			tests[i].State = core.StateTimedOut
		}
	}
	return tests, err
}

func (s *stubAborter) Abort(ctx context.Context, id core.RunID) ([]core.TestStatus, error) {
	defer func() { s.calls <- id }()
	s.mu.Lock()
	if s.failures > 0 {
		s.failures--
		s.mu.Unlock()
		return nil, errors.New("database is away")
	}
	s.mu.Unlock()
	tests, err := s.Tests(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []core.TestStatus
	for _, t := range tests {
		if !t.State.Final() {
			t.State = core.StateTimedOut
			out = append(out, t)
		}
	}
	s.mu.Lock()
	s.aborted[id] = true
	s.mu.Unlock()
	return out, nil
}

type demo struct {
	t       *testing.T
	store   *stubAborter
	clock   *core.FakeClock
	events  *httpapi.Events
	handler http.Handler
}

func newDemo(t *testing.T, limits httpapi.Limits) demo {
	t.Helper()
	d := demo{
		t:      t,
		store:  newStubAborter(),
		clock:  core.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
		events: httpapi.NewEvents(0),
	}
	limits.Aborter = d.store
	suites := map[string]httpapi.Suite{
		"two": {Binary: core.Binary{Hash: "h"}, Tests: []core.Test{{Name: "TestA"}, {Name: "TestB"}}},
	}
	d.handler = httpapi.NewHandler(d.store, suites, 0,
		httpapi.WithEvents(d.events), httpapi.WithClock(d.clock), httpapi.WithShutdown(t.Context()),
		httpapi.WithLimits(limits))
	return d
}

// start asks for a run from remote, with the X-Forwarded-For lines given, and
// returns the status and the ID of the run it names.
func (d demo) start(remote string, forwarded ...string) (int, core.RunID) {
	d.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(`{"suite":"two"}`))
	req.RemoteAddr = remote
	for _, line := range forwarded {
		req.Header.Add("X-Forwarded-For", line)
	}
	rec := httptest.NewRecorder()
	d.handler.ServeHTTP(rec, req)
	var body struct {
		ID    core.RunID `json:"id"`
		RunID core.RunID `json:"run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		d.t.Fatal(err)
	}
	return rec.Code, body.ID + body.RunID
}

func (d demo) want(code int, remote string, forwarded ...string) core.RunID {
	d.t.Helper()
	got, id := d.start(remote, forwarded...)
	if got != code {
		d.t.Fatalf("run from %s %q: status %d, want %d", remote, forwarded, got, code)
	}
	return id
}

// pass runs every queued test of the store to a pass.
func (d demo) pass() {
	d.t.Helper()
	for {
		shard, lease, err := d.store.Claim(d.t.Context(), "w1", time.Minute)
		if errors.Is(err, core.ErrNoWork) {
			return
		}
		if err != nil {
			d.t.Fatal(err)
		}
		var results []core.Result
		for _, test := range shard.Tests {
			results = append(results, core.Result{TestID: test.ID, Outcome: core.OutcomePassed})
		}
		if _, err := d.store.Record(d.t.Context(), lease, results); err != nil {
			d.t.Fatal(err)
		}
	}
}

// aborted waits for a call to Abort. The timeout only stops a broken test.
func (d demo) aborted(want core.RunID) {
	d.t.Helper()
	select {
	case got := <-d.store.calls:
		if got != want {
			d.t.Fatalf("aborted run %s, want %s", got, want)
		}
	case <-time.After(5 * time.Second):
		d.t.Fatal("no run was aborted")
	}
}

func TestOneRunPerVisitor(t *testing.T) {
	d := newDemo(t, httpapi.Limits{})
	first := d.want(http.StatusCreated, "203.0.113.5:1000")
	// Another connection, and a header that claims to be someone else.
	if id := d.want(http.StatusTooManyRequests, "203.0.113.5:2000", "198.51.100.1"); id != first {
		t.Errorf("refusal names run %q, want %q", id, first)
	}
	d.want(http.StatusCreated, "203.0.113.6:1000")
	d.pass()
	d.want(http.StatusCreated, "203.0.113.5:1000")
}

func TestVisitorBehindProxy(t *testing.T) {
	d := newDemo(t, httpapi.Limits{MaxRuns: 100, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}})
	const proxy = "10.1.2.3:5555"
	d.want(http.StatusCreated, proxy, "203.0.113.5")
	d.want(http.StatusCreated, proxy, "203.0.113.6")
	// What comes before the proxy's own entry is the client's to invent.
	d.want(http.StatusTooManyRequests, proxy, "198.51.100.1, 203.0.113.5")
	d.want(http.StatusTooManyRequests, proxy, "198.51.100.2", "203.0.113.5")
	// Without a usable header the visitor is the proxy itself.
	d.want(http.StatusCreated, proxy)
	d.want(http.StatusTooManyRequests, proxy, "nonsense")
	// Not from the proxy, so the header is not read.
	d.want(http.StatusCreated, "192.0.2.1:1", "203.0.113.5")
	// One IPv6 host has a whole /64.
	d.want(http.StatusCreated, proxy, "2001:db8:1:2::1")
	d.want(http.StatusTooManyRequests, "[2001:db8:1:2:ffff::9]:1")
	d.want(http.StatusCreated, "[2001:db8:1:3::1]:1")
	// An IPv4 address is the same visitor however it is written.
	d.want(http.StatusTooManyRequests, "[::ffff:203.0.113.6]:1")
}

func TestMaxRuns(t *testing.T) {
	d := newDemo(t, httpapi.Limits{MaxRuns: 2})
	d.want(http.StatusCreated, "203.0.113.1:1")
	d.want(http.StatusCreated, "203.0.113.2:1")
	d.want(http.StatusServiceUnavailable, "203.0.113.3:1")
	d.pass()
	d.want(http.StatusCreated, "203.0.113.3:1")
}

func TestMaxRunsUnderConcurrency(t *testing.T) {
	d := newDemo(t, httpapi.Limits{MaxRuns: 3})
	var wg sync.WaitGroup
	codes := make(chan int, 20)
	for i := range cap(codes) {
		wg.Go(func() {
			// Ten visitors, each asking twice.
			code, _ := d.start(netip.AddrPortFrom(netip.AddrFrom4([4]byte{203, 0, 113, byte(i % 10)}), 1).String())
			codes <- code
		})
	}
	wg.Wait()
	close(codes)
	created := 0
	for code := range codes {
		if code == http.StatusCreated {
			created++
		}
	}
	if created != 3 {
		t.Errorf("%d runs created, want 3", created)
	}
}

func TestTimeLimit(t *testing.T) {
	d := newDemo(t, httpapi.Limits{})
	d.store.failures = 1
	id := d.want(http.StatusCreated, "203.0.113.5:1")
	events, err := d.events.Subscribe(t.Context(), id, 0)
	if err != nil {
		t.Fatal(err)
	}

	d.clock.Advance(httpapi.DefaultTimeLimit - time.Nanosecond)
	select {
	case <-d.store.calls:
		t.Fatal("aborted before the time limit")
	default:
	}
	d.clock.Advance(time.Nanosecond)
	d.aborted(id)
	d.want(http.StatusTooManyRequests, "203.0.113.5:1")

	// The first Abort failed. The next comes a second later, which the clock is
	// asked for only after the failure, so keep moving it until it arrives.
	for retried := false; !retried; {
		d.clock.Advance(time.Second)
		select {
		case <-d.store.calls:
			retried = true
		case <-time.After(10 * time.Millisecond):
		}
	}
	for range 2 {
		ev, ok := read(t, events)
		if !ok || ev.State != core.StateTimedOut || ev.RunID != id || ev.At.IsZero() {
			t.Fatalf("event = %+v, %t", ev, ok)
		}
	}
	d.want(http.StatusCreated, "203.0.113.5:1")
}

func TestLimitsNeedEvents(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("no panic without events")
		}
	}()
	httpapi.NewHandler(newStubAborter(), nil, 0, httpapi.WithLimits(httpapi.Limits{Aborter: newStubAborter()}))
}

func TestWeb(t *testing.T) {
	files := fstest.MapFS{
		"index.html":    {Data: []byte("<!doctype html>the page")},
		"assets/app.js": {Data: []byte("the script")},
	}
	handler := httpapi.NewHandler(newStubAborter(), nil, 0, httpapi.WithWeb(files))
	for path, want := range map[string]struct {
		code     int
		contains string
	}{
		"/":                 {http.StatusOK, "the page"},
		"/assets/app.js":    {http.StatusOK, "the script"},
		"/assets":           {http.StatusNotFound, ""},
		"/assets/":          {http.StatusNotFound, ""},
		"/metrics":          {http.StatusNotFound, ""},
		"/api/nothing":      {http.StatusNotFound, ""},
		"/api/suites":       {http.StatusOK, `"suites"`},
		"/../../etc/passwd": {0, ""},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if want.code == 0 {
			if rec.Code == http.StatusOK {
				t.Errorf("%s: served %q", path, rec.Body)
			}
			continue
		}
		if rec.Code != want.code || !strings.Contains(rec.Body.String(), want.contains) {
			t.Errorf("%s: status %d, body %q", path, rec.Code, rec.Body)
		}
	}
}
