package coretest

import (
	"context"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// receive waits for the next event. The timeout only stops a broken
// implementation from hanging the tests.
func receive(t *testing.T, ch <-chan core.Event) (core.Event, bool) {
	t.Helper()
	select {
	case ev, ok := <-ch:
		return ev, ok
	case <-time.After(5 * time.Second):
		t.Fatal("no event arrived")
		return core.Event{}, false
	}
}

// TestEvents runs the contract of core.Events.
func TestEvents(t *testing.T, newEvents func(t *testing.T) core.Events) {
	events := newEvents(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	events.Publish(ctx,
		core.Event{RunID: "1", TestID: "a"},
		core.Event{RunID: "2", TestID: "other run"},
		core.Event{RunID: "1", TestID: "b"},
	)
	ch, err := events.Subscribe(ctx, "1", 0)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	first, _ := receive(t, ch)
	second, _ := receive(t, ch)
	if first.TestID != "a" || second.TestID != "b" || first.Seq <= 0 || second.Seq <= first.Seq {
		t.Fatalf("replayed %+v then %+v", first, second)
	}

	// Resume after the first event, as a reconnecting view does.
	resumed, err := events.Subscribe(ctx, "1", first.Seq)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if got, _ := receive(t, resumed); got != second {
		t.Errorf("resumed at %+v, want %+v", got, second)
	}

	events.Publish(ctx, core.Event{RunID: "1", TestID: "c"})
	for name, c := range map[string]<-chan core.Event{"first": ch, "resumed": resumed} {
		if got, _ := receive(t, c); got.TestID != "c" || got.Seq <= second.Seq {
			t.Errorf("%s subscriber got %+v", name, got)
		}
	}

	cancel()
	if ev, ok := receive(t, ch); ok {
		t.Errorf("channel still open after cancel, got %+v", ev)
	}
}
