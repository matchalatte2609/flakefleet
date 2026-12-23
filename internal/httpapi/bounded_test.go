package httpapi_test

import (
	"context"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/coretest"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
)

func TestBoundedEventsContract(t *testing.T) {
	coretest.TestEvents(t, func(*testing.T) core.Events { return httpapi.NewEvents(100) })
}

// read takes the next event. The timeout only stops a broken test from hanging.
func read(t *testing.T, ch <-chan core.Event) (core.Event, bool) {
	t.Helper()
	select {
	case ev, ok := <-ch:
		return ev, ok
	case <-time.After(5 * time.Second):
		t.Fatal("no event arrived")
		return core.Event{}, false
	}
}

func TestBoundedEventsDiscard(t *testing.T) {
	events := httpapi.NewEvents(3)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	put := func(run core.RunID, ids ...core.TestID) {
		for _, id := range ids {
			events.Publish(ctx, core.Event{RunID: run, TestID: id})
		}
	}
	subscribe := func(after int64) <-chan core.Event {
		ch, err := events.Subscribe(ctx, "1", after)
		if err != nil {
			t.Fatal(err)
		}
		return ch
	}
	expect := func(ch <-chan core.Event, ids ...core.TestID) {
		t.Helper()
		for _, id := range ids {
			if ev, ok := read(t, ch); !ok || ev.TestID != id {
				t.Fatalf("got %+v, %t; want test %s", ev, ok, id)
			}
		}
	}

	put("1", "a", "b", "c", "d", "e")
	// What was discarded is skipped, for a new view and for a resumed one.
	expect(subscribe(0), "c", "d", "e")
	expect(subscribe(1), "c", "d", "e")
	expect(subscribe(4), "e")

	// What was held when it subscribed still arrives, however much follows, and
	// then the channel closes because some of what followed is gone.
	slow := subscribe(0)
	put("1", "f", "g", "h", "i")
	expect(slow, "c", "d", "e")
	if ev, ok := read(t, slow); ok {
		t.Fatalf("got %+v, want the channel closed", ev)
	}

	// A subscriber that keeps up is not closed, whatever other runs publish.
	keeping := subscribe(9)
	for _, id := range []core.TestID{"j", "k", "l", "m", "n"} {
		put("2", "x")
		put("1", id)
		expect(keeping, id)
	}
}
