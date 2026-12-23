package sched

import (
	"cmp"
	"slices"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// ShardSize is how many tests a shard holds.
const ShardSize = 10

var _ core.Sharder = LongestFirst

// LongestFirst is a core.Sharder that orders tests by how long they last took,
// longest first, and cuts them into shards of ShardSize.
//
// A test with no known duration goes ahead of all the others: it could be the
// longest, and finding that out at the end of a run costs the most. Unknown
// tests, and tests that took equally long, keep the suite's order, so with no
// durations at all the suite's order stays.
func LongestFirst(tests []core.Test, durations map[string]time.Duration) [][]core.Test {
	ordered := slices.Clone(tests)
	slices.SortStableFunc(ordered, func(a, b core.Test) int {
		x, knownA := durations[a.Name]
		y, knownB := durations[b.Name]
		switch {
		case knownA && knownB:
			return cmp.Compare(y, x)
		case knownA:
			return 1
		case knownB:
			return -1
		default:
			return 0
		}
	})
	return slices.Collect(slices.Chunk(ordered, ShardSize))
}
