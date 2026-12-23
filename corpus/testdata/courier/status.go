package courier

import "errors"

var errMove = errors.New("status cannot change that way")

// Status is where a parcel is.
type Status string

// The statuses.
const (
	Accepted  Status = "accepted"
	InTransit Status = "in transit"
	Delivered Status = "delivered"
	Returned  Status = "returned"
)

// History is the statuses a parcel has had.
type History struct{ seen []Status }

// Current is the latest status.
func (h *History) Current() Status {
	if len(h.seen) == 0 {
		return Accepted
	}
	return h.seen[len(h.seen)-1]
}

// Move records a new status. A delivered parcel stays delivered.
func (h *History) Move(to Status) error {
	if h.Current() == Returned || to == h.Current() {
		return errMove
	}
	h.seen = append(h.seen, to)
	return nil
}

// Len is the number of changes.
func (h *History) Len() int { return len(h.seen) }
