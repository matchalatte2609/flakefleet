package booking

import (
	"errors"
	"math/rand/v2"
	"sync"
	"time"
)

var (
	errNoRoom = errors.New("no room free")
	errParty  = errors.New("party too large for the room")
)

// Assign gives a guest one of the free rooms, spreading wear across them.
func Assign(free []int) (int, error) {
	if len(free) == 0 {
		return 0, errNoRoom
	}
	return free[rand.IntN(len(free))], nil
}

// Capacity is how many guests a kind of room sleeps.
func Capacity(kind string) int {
	switch kind {
	case "single":
		return 1
	case "double":
		return 2
	default:
		return 4
	}
}

// CheckParty refuses parties that do not fit.
func CheckParty(kind string, guests int) error {
	if guests > Capacity(kind) {
		return errParty
	}
	return nil
}

// Housekeeping tracks which rooms are ready for a new guest.
type Housekeeping struct {
	mu    sync.Mutex
	ready map[int]bool
}

// NewHousekeeping returns a board with every room ready.
func NewHousekeeping(rooms ...int) *Housekeeping {
	h := &Housekeeping{ready: map[int]bool{}}
	for _, r := range rooms {
		h.ready[r] = true
	}
	return h
}

// CheckOut marks a room as waiting to be cleaned.
func (h *Housekeeping) CheckOut(room int) { h.set(room, false) }

// Cleaned marks a room as ready.
func (h *Housekeeping) Cleaned(room int) { h.set(room, true) }

func (h *Housekeeping) set(room int, ready bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ready[room] = ready
}

// Ready reports whether a room can take a guest.
func (h *Housekeeping) Ready(room int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ready[room]
}

// AwaitReady waits for a room to be ready.
func (h *Housekeeping) AwaitReady(room int) {
	for !h.Ready(room) {
		time.Sleep(10 * time.Millisecond)
	}
}
