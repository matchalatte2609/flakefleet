package library

import "slices"

// HoldQueue is the line of members waiting for one title.
type HoldQueue struct{ members []string }

// Add puts a member at the back of the line.
func (q *HoldQueue) Add(member string) {
	q.members = append(q.members, member)
}

// Next takes the member at the front.
func (q *HoldQueue) Next() (string, bool) {
	if len(q.members) == 0 {
		return "", false
	}
	m := q.members[0]
	q.members = q.members[1:]
	return m, true
}

// Position is the place of a member in line, from 1, or 0 if absent.
func (q *HoldQueue) Position(member string) int {
	return slices.Index(q.members, member) + 1
}

// Cancel takes a member out of the line.
func (q *HoldQueue) Cancel(member string) {
	q.members = slices.DeleteFunc(q.members, func(m string) bool { return m == member })
}

// Len is the number of members waiting.
func (q *HoldQueue) Len() int { return len(q.members) }
