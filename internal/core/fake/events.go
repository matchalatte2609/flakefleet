package fake

import (
	"context"
	"sync"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// Events is a core.Events that keeps every event, so no subscriber ever falls
// too far behind.
type Events struct {
	mu  sync.Mutex
	log []core.Event // log[i] has Seq i+1
	// changed is closed and replaced on every Publish.
	changed chan struct{}
}

var _ core.Events = (*Events)(nil)

// NewEvents returns an empty Events.
func NewEvents() *Events {
	return &Events{changed: make(chan struct{})}
}

// Publish implements core.Events.
func (e *Events) Publish(_ context.Context, events ...core.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()

	for _, ev := range events {
		ev.Seq = int64(len(e.log) + 1)
		e.log = append(e.log, ev)
	}
	close(e.changed)
	e.changed = make(chan struct{})
}

// Subscribe implements core.Events.
func (e *Events) Subscribe(ctx context.Context, id core.RunID, after int64) (<-chan core.Event, error) {
	out := make(chan core.Event)
	go func() {
		defer close(out)
		next := int(max(after, 0))
		for {
			e.mu.Lock()
			var pending []core.Event
			if next < len(e.log) {
				pending = e.log[next:]
				next = len(e.log)
			}
			changed := e.changed
			e.mu.Unlock()

			for _, ev := range pending {
				if ev.RunID != id {
					continue
				}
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
		}
	}()
	return out, nil
}
