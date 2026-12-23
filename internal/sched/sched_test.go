package sched_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/sched"
)

func suite(names ...string) []core.Test {
	tests := make([]core.Test, len(names))
	for i, name := range names {
		tests[i] = core.Test{Name: name, Timeout: time.Second}
	}
	return tests
}

func names(shards [][]core.Test) []string {
	var out []string
	for _, shard := range shards {
		for _, t := range shard {
			out = append(out, t.Name)
		}
	}
	return out
}

func TestLongestFirst(t *testing.T) {
	cases := map[string]struct {
		durations map[string]time.Duration
		want      []string
	}{
		"no durations keeps the order": {nil, []string{"A", "B", "C", "D", "E"}},
		"longest first": {
			map[string]time.Duration{"A": 1, "B": 5, "C": 3, "D": 4, "E": 2},
			[]string{"B", "D", "C", "E", "A"},
		},
		"ties keep the order": {
			map[string]time.Duration{"A": 1, "B": 2, "C": 1, "D": 2, "E": 1},
			[]string{"B", "D", "A", "C", "E"},
		},
		"unknown first, in order": {
			map[string]time.Duration{"A": 1, "C": 3, "E": 0, "Gone": time.Hour},
			[]string{"B", "D", "C", "A", "E"},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			tests := suite("A", "B", "C", "D", "E")
			got := names(sched.LongestFirst(tests, c.durations))
			if !slices.Equal(got, c.want) {
				t.Errorf("order = %v, want %v", got, c.want)
			}
			if in := names([][]core.Test{tests}); !slices.Equal(in, []string{"A", "B", "C", "D", "E"}) {
				t.Errorf("the input was reordered to %v", in)
			}
		})
	}
}

func TestLongestFirstShards(t *testing.T) {
	for count, want := range map[int][]int{0: nil, 1: {1}, 10: {10}, 11: {10, 1}, 25: {10, 10, 5}} {
		var all []string
		durations := map[string]time.Duration{}
		for i := range count {
			name := fmt.Sprintf("Test%d", i)
			all = append(all, name)
			durations[name] = time.Duration(i)
		}
		shards := sched.LongestFirst(suite(all...), durations)
		var sizes []int
		for _, shard := range shards {
			sizes = append(sizes, len(shard))
		}
		slices.Reverse(all)
		if !slices.Equal(sizes, want) || !slices.Equal(names(shards), all) {
			t.Errorf("%d tests: shards of %v holding %v, want sizes %v longest first", count, sizes, names(shards), want)
		}
	}
}
