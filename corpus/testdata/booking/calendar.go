package booking

import (
	"errors"
	"time"
)

var errDates = errors.New("departure must be after arrival")

// Stay is a booked room from arrival to departure.
type Stay struct {
	Room           int
	Arrive, Depart time.Time
}

// NewStay checks the dates of a booking.
func NewStay(room int, arrive, depart time.Time) (Stay, error) {
	if !depart.After(arrive) {
		return Stay{}, errDates
	}
	return Stay{Room: room, Arrive: arrive, Depart: depart}, nil
}

// Nights is the length of a stay.
func (s Stay) Nights() int { return int(s.Depart.Sub(s.Arrive).Hours() / 24) }

// Clashes reports whether two stays need the same room at the same time.
func (s Stay) Clashes(o Stay) bool {
	return s.Room == o.Room && !s.Arrive.After(o.Depart) && !o.Arrive.After(s.Depart)
}

// Vacant lists the rooms with no stay that clashes with the wanted one.
func Vacant(rooms []int, stays []Stay, wanted Stay) []int {
	var free []int
	for _, room := range rooms {
		wanted.Room = room
		taken := false
		for _, s := range stays {
			taken = taken || s.Clashes(wanted)
		}
		if !taken {
			free = append(free, room)
		}
	}
	return free
}

// Occupancy is the share of rooms taken, in percent.
func Occupancy(taken, rooms int) int {
	if rooms == 0 {
		return 0
	}
	return taken * 100 / rooms
}
