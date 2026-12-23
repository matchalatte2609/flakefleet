package shop

import (
	"os"
	"sync"
	"time"
)

// Notice is a message to a customer.
type Notice struct{ Channel, Text string }

// FirstDelivery returns the first notice to arrive, preferring email.
func FirstDelivery(email, sms <-chan Notice) Notice {
	select {
	case n := <-email:
		return n
	case n := <-sms:
		return n
	}
}

// Outbox sends queued notices in the background.
type Outbox struct {
	queue chan Notice
	mu    sync.Mutex
	sent  []Notice
}

// NewOutbox returns a running outbox.
func NewOutbox() *Outbox {
	o := &Outbox{queue: make(chan Notice, 16)}
	go func() {
		for n := range o.queue {
			o.mu.Lock()
			o.sent = append(o.sent, n)
			o.mu.Unlock()
		}
	}()
	return o
}

// Queue adds a notice.
func (o *Outbox) Queue(n Notice) { o.queue <- n }

// Sent is how many notices have gone out.
func (o *Outbox) Sent() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.sent)
}

// Drain waits for at least n notices to go out.
func (o *Outbox) Drain(n int) {
	for o.Sent() < n {
		time.Sleep(10 * time.Millisecond)
	}
}

// AwaitFile waits for a delivery receipt to appear.
func AwaitFile(path string) {
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
