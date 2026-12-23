package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// The event stream of GET /api/runs/{id}/events is server-sent events:
//
//	event: hello  data: StreamHello  first on every connection
//	event: test   data: TestEvent    one change of a test's state
//	event: ping   data: {}           every PingInterval, so a dead connection shows
//
// "hello" and "test" carry an id. A client that sends the last one back, in the
// Last-Event-ID header or the last_event_id query parameter, gets the events
// after it. An ID from another coordinator process cannot be resumed, so the
// stream then starts from the first event this process has.
//
// Events are not durable, so a client loads the run from GET /api/runs/{id}
// after every "hello" and applies the events on top of it.

// PingInterval is how often an idle event stream sends a ping.
const PingInterval = 10 * time.Second

const (
	// retryDelay is how long a browser waits before it reconnects.
	retryDelay = time.Second
	// writeTimeout drops a client that has stopped reading.
	writeTimeout = 10 * time.Second
)

// StreamHello is the data of a "hello" event.
type StreamHello struct {
	// Resumed is true when the stream continues after the ID the client sent.
	Resumed bool `json:"resumed"`
}

// TestEvent is the data of a "test" event.
type TestEvent struct {
	TestID core.TestID    `json:"test_id"`
	State  core.TestState `json:"state"`
	Worker core.WorkerID  `json:"worker,omitempty"`
	At     time.Time      `json:"at"`
}

func (a *api) stream(w http.ResponseWriter, r *http.Request) {
	id := core.RunID(r.PathValue("id"))
	if _, err := a.runs.Run(r.Context(), id); err != nil {
		writeFailure(w, err)
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(a.shutdown, cancel)()

	after, resumed := a.resumeFrom(r)
	events, err := a.events.Subscribe(ctx, id, after)
	if err != nil {
		writeFailure(w, err)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	// Stops nginx from holding the stream back.
	w.Header().Set("X-Accel-Buffering", "no")

	out := http.NewResponseController(w)
	// The deadline belongs to the connection, which may serve another request.
	defer func() { _ = out.SetWriteDeadline(time.Time{}) }()
	send := func(id, event string, data any) bool {
		body, err := json.Marshal(data)
		if err != nil {
			return false
		}
		var message strings.Builder
		if id != "" {
			fmt.Fprintf(&message, "id: %s\n", id)
		}
		fmt.Fprintf(&message, "event: %s\ndata: %s\n\n", event, body)
		// A socket deadline is real time, whatever the injected clock says. Not
		// every ResponseWriter has one, so the error does not matter.
		_ = out.SetWriteDeadline(time.Now().Add(writeTimeout))
		if _, err := w.Write([]byte(message.String())); err != nil {
			return false
		}
		return out.Flush() == nil
	}

	ping := a.clock.After(PingInterval)
	if _, err := fmt.Fprintf(w, "retry: %d\n", retryDelay.Milliseconds()); err != nil {
		return
	}
	if !send(a.eventID(after), "hello", StreamHello{Resumed: resumed}) {
		return
	}
	for {
		select {
		case ev, open := <-events:
			// A closed channel means this subscriber fell behind. Ending the
			// response makes the client reconnect and resume.
			if !open || !send(a.eventID(ev.Seq), "test", TestEvent{TestID: ev.TestID, State: ev.State, Worker: ev.Worker, At: ev.At}) {
				return
			}
		case <-ping:
			ping = a.clock.After(PingInterval)
			if !send("", "ping", struct{}{}) {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

func (a *api) eventID(seq int64) string {
	return a.epoch + "-" + strconv.FormatInt(seq, 10)
}

// resumeFrom returns the Seq to subscribe after, and whether it came from an ID
// that this handler gave out.
func (a *api) resumeFrom(r *http.Request) (int64, bool) {
	// The header is newer than the query: a browser sets it when it reconnects
	// on its own, to the URL it first opened.
	last := r.Header.Get("Last-Event-ID")
	if last == "" {
		last = r.URL.Query().Get("last_event_id")
	}
	epoch, number, _ := strings.Cut(last, "-")
	if epoch != a.epoch {
		return 0, false
	}
	seq, err := strconv.ParseInt(number, 10, 64)
	if err != nil || seq < 0 {
		return 0, false
	}
	return seq, true
}
