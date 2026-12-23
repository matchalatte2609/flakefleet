package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/fake"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
)

type message struct{ id, event, data string }

type stream struct {
	t      *testing.T
	lines  *bufio.Scanner
	cancel context.CancelFunc
}

// open connects to the stream of a run. The timeout only stops a broken test
// from hanging.
func open(t *testing.T, url, lastID string) stream {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if got := resp.Header.Get("Content-Type"); resp.StatusCode != http.StatusOK || got != "text/event-stream" {
		t.Fatalf("status %d, content type %q", resp.StatusCode, got)
	}
	return stream{t: t, lines: bufio.NewScanner(resp.Body), cancel: cancel}
}

// next returns the next message, or false when the server ends the stream.
func (s stream) next() (message, bool) {
	s.t.Helper()
	var m message
	for s.lines.Scan() {
		field, value, _ := strings.Cut(s.lines.Text(), ": ")
		switch field {
		case "id":
			m.id = value
		case "event":
			m.event = value
		case "data":
			m.data = value
		case "":
			return m, true
		}
	}
	if err := s.lines.Err(); err != nil {
		s.t.Fatal(err)
	}
	return m, false
}

func (s stream) hello(resumed bool) message {
	s.t.Helper()
	m, ok := s.next()
	var hello httpapi.StreamHello
	if !ok || m.event != "hello" || m.id == "" || json.Unmarshal([]byte(m.data), &hello) != nil || hello.Resumed != resumed {
		s.t.Fatalf("first message = %+v, %t; want hello with resumed=%t", m, ok, resumed)
	}
	return m
}

func (s stream) test(want core.TestID) message {
	s.t.Helper()
	m, ok := s.next()
	var ev httpapi.TestEvent
	if !ok || m.event != "test" || json.Unmarshal([]byte(m.data), &ev) != nil || ev.TestID != want {
		s.t.Fatalf("message = %+v, %t; want the event of test %s", m, ok, want)
	}
	return m
}

func newRun(t *testing.T) (*fake.Store, core.Run) {
	t.Helper()
	store := fake.NewStore(core.SystemClock{}, nil)
	run, err := store.CreateRun(t.Context(), core.RunSpec{Shards: [][]core.Test{{{Name: "TestA"}}}})
	if err != nil {
		t.Fatal(err)
	}
	return store, run
}

func serve(t *testing.T, store core.Runs, options ...httpapi.Option) string {
	t.Helper()
	server := httptest.NewServer(httpapi.NewHandler(store, nil, 0, options...))
	t.Cleanup(server.Close)
	return server.URL
}

func publish(events core.Events, run core.RunID, test core.TestID) {
	events.Publish(context.Background(), core.Event{RunID: run, TestID: test, State: core.StateLeased, Worker: "w1"})
}

func TestStreamResumes(t *testing.T) {
	store, run := newRun(t)
	events := fake.NewEvents()
	url := serve(t, store, httpapi.WithEvents(events)) + "/api/runs/" + string(run.ID) + "/events"

	publish(events, run.ID, "1")
	first := open(t, url, "")
	first.hello(false)
	first.test("1")
	publish(events, "other", "9")
	publish(events, run.ID, "2")
	last := first.test("2")
	first.cancel()

	// Published while nobody is connected.
	publish(events, run.ID, "3")

	second := open(t, url, last.id)
	second.hello(true)
	second.test("3")
	publish(events, run.ID, "4")
	second.test("4")

	// A browser cannot set the header on a new EventSource.
	third := open(t, url+"?last_event_id="+last.id, "")
	third.hello(true)
	third.test("3")
}

func TestStreamAfterRestart(t *testing.T) {
	store, run := newRun(t)
	path := "/api/runs/" + string(run.ID) + "/events"

	before := fake.NewEvents()
	old := open(t, serve(t, store, httpapi.WithEvents(before))+path, "")
	old.hello(false)
	for _, id := range []core.TestID{"1", "2", "3"} {
		publish(before, run.ID, id)
	}
	old.test("1")
	old.test("2")
	last := old.test("3")

	// The new process numbers its events from 1 again, below the client's ID.
	after := fake.NewEvents()
	url := serve(t, store, httpapi.WithEvents(after)) + path
	publish(after, run.ID, "4")
	for _, lastID := range []string{last.id, "nonsense", "-", "x-99"} {
		s := open(t, url, lastID)
		hello := s.hello(false)
		if hello.id == last.id {
			t.Errorf("Last-Event-ID %q: hello kept the old ID", lastID)
		}
		s.test("4")
	}
}

func TestStreamPings(t *testing.T) {
	store, run := newRun(t)
	clock := core.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	url := serve(t, store, httpapi.WithEvents(fake.NewEvents()), httpapi.WithClock(clock))
	s := open(t, url+"/api/runs/"+string(run.ID)+"/events", "")
	s.hello(false)
	for range 2 {
		clock.Advance(httpapi.PingInterval)
		if m, ok := s.next(); !ok || m.event != "ping" || m.id != "" {
			t.Fatalf("message = %+v, %t; want a ping without an ID", m, ok)
		}
	}
}

func TestStreamEndsOnShutdown(t *testing.T) {
	store, run := newRun(t)
	ctx, shutdown := context.WithCancel(t.Context())
	url := serve(t, store, httpapi.WithEvents(fake.NewEvents()), httpapi.WithShutdown(ctx))
	s := open(t, url+"/api/runs/"+string(run.ID)+"/events", "")
	s.hello(false)
	shutdown()
	if m, ok := s.next(); ok {
		t.Fatalf("got %+v, want the end of the stream", m)
	}
}

// lagging closes every subscription, as core.Events does to a slow subscriber.
type lagging struct{ core.Events }

func (lagging) Subscribe(context.Context, core.RunID, int64) (<-chan core.Event, error) {
	ch := make(chan core.Event)
	close(ch)
	return ch, nil
}

func TestStreamEndsWhenSubscriberFallsBehind(t *testing.T) {
	store, run := newRun(t)
	url := serve(t, store, httpapi.WithEvents(lagging{}))
	s := open(t, url+"/api/runs/"+string(run.ID)+"/events", "")
	s.hello(false)
	if m, ok := s.next(); ok {
		t.Fatalf("got %+v, want the end of the stream", m)
	}
}

func TestStreamAndSuiteRoutes(t *testing.T) {
	store, _ := newRun(t)
	get := func(handler http.Handler, path string) (int, string) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		body, err := io.ReadAll(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		return rec.Code, strings.TrimSpace(string(body))
	}
	suites := map[string]httpapi.Suite{"b": {}, "a": {Tests: make([]core.Test, 2)}}
	live := httpapi.NewHandler(store, suites, 0, httpapi.WithEvents(fake.NewEvents()))

	if code, body := get(live, "/api/runs/999/events"); code != http.StatusNotFound {
		t.Errorf("unknown run: %d %s", code, body)
	}
	if code, _ := get(httpapi.NewHandler(store, nil, 0), "/api/runs/1/events"); code != http.StatusNotFound {
		t.Errorf("without events: %d", code)
	}
	want := `{"suites":[{"name":"a","tests":2},{"name":"b","tests":0}]}`
	if code, body := get(live, "/api/suites"); code != http.StatusOK || body != want {
		t.Errorf("suites: %d %s, want %s", code, body, want)
	}
}
