package httpapi

import (
	"context"
	"sync"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// DefaultEventHistory is how many events NewEvents keeps when not told: enough
// for dozens of runs of a few hundred tests, in a few megabytes.
const DefaultEventHistory = 10_000

// Events is a core.Events that keeps only the latest events, of all runs
// together, so that a coordinator that runs for weeks does not grow. It is safe
// for concurrent use.
type Events struct {
	mu sync.Mutex
	// ring holds the event with Seq s at (s-1) % len(ring).
	ring []core.Event
	last int64
	// changed is closed and replaced on every Publish.
	changed chan struct{}
}

var _ core.Events = (*Events)(nil)

// NewEvents returns an Events that keeps the latest history events. Zero or
// less means DefaultEventHistory.
func NewEvents(history int) *Events {
	if history <= 0 {
		history = DefaultEventHistory
	}
	return &Events{ring: make([]core.Event, history), changed: make(chan struct{})}
}

// Publish implements core.Events. It never waits for a subscriber.
func (e *Events) Publish(_ context.Context, events ...core.Event) {
	if len(events) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ev := range events {
		e.last++
		ev.Seq = e.last
		e.ring[(e.last-1)%int64(len(e.ring))] = ev
	}
	close(e.changed)
	e.changed = make(chan struct{})
}

// Subscribe implements core.Events. Events after `after` that have already been
// discarded are skipped. The channel closes if an event is discarded before this
// subscriber has got to it.
func (e *Events) Subscribe(ctx context.Context, id core.RunID, after int64) (<-chan core.Event, error) {
	// What is held now is taken at once, so that events published before the
	// goroutine gets going cannot push it out.
	e.mu.Lock()
	pending, cursor, changed := e.since(id, max(after, e.oldest()-1))
	e.mu.Unlock()

	out := make(chan core.Event)
	go func() {
		defer close(out)
		for {
			for _, ev := range pending {
				select {
				case out <- ev:
				case <-ctx.Done():
					return
				}
			}
			select {
			case <-changed:
			case <-ctx.Done():
				return
			}
			e.mu.Lock()
			behind := cursor < e.oldest()-1
			if !behind {
				pending, cursor, changed = e.since(id, cursor)
			}
			e.mu.Unlock()
			if behind {
				return
			}
		}
	}()
	return out, nil
}

// oldest is the Seq of the oldest event held. The caller holds mu.
func (e *Events) oldest() int64 {
	return max(1, e.last-int64(len(e.ring))+1)
}

// since returns the events of a run after seq, the Seq that has then been looked
// at, and the channel that closes on the next Publish. The caller holds mu, and
// seq is at least oldest()-1.
func (e *Events) since(id core.RunID, seq int64) ([]core.Event, int64, <-chan struct{}) {
	var out []core.Event
	for s := seq + 1; s <= e.last; s++ {
		if ev := e.ring[(s-1)%int64(len(e.ring))]; ev.RunID == id {
			out = append(out, ev)
		}
	}
	return out, max(seq, e.last), e.changed
}
