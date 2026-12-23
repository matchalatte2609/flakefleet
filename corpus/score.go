package corpus

import (
	"fmt"
	"maps"
	"slices"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// RateRecall is how many flaky tests of one failure rate were reported FLAKY.
type RateRecall struct {
	FailureRate   float64
	Caught, Total int
}

// Report compares the final states of tests with the key. A test counts as
// reported flaky when its state is FLAKY, and as truly flaky when the key says
// KindFlaky, whether or not it happened to fail while it ran.
type Report struct {
	TruePositives  int
	FalsePositives int
	FalseNegatives int
	TrueNegatives  int
	// Precision is the share of tests reported flaky that are. It is 0 if none
	// was reported.
	Precision float64
	// Recall is the share of the flaky tests scored that were reported. It is 0
	// if none was scored.
	Recall float64
	// ByRate splits Recall by failure rate, lowest rate first.
	ByRate []RateRecall
}

// Score scores the final states of sample tests, given by test name. It scores
// only the tests it is given, so a run of one suite can be scored on its own;
// the caller checks that none is missing. It refuses a name that the key does
// not hold and a state that is not final.
func Score(states map[string]core.TestState) (Report, error) {
	key := map[string]Entry{}
	for _, e := range Key() {
		key[e.Name] = e
	}
	var report Report
	byRate := map[float64]*RateRecall{}
	for _, name := range slices.Sorted(maps.Keys(states)) {
		entry, ok := key[name]
		if !ok {
			return Report{}, fmt.Errorf("score: the key holds no test %q", name)
		}
		state := states[name]
		if !state.Final() {
			return Report{}, fmt.Errorf("score: test %q is %s, not final", name, state)
		}
		reported := state == core.StateFlaky
		if entry.Kind != KindFlaky {
			if reported {
				report.FalsePositives++
			} else {
				report.TrueNegatives++
			}
			continue
		}
		rate := byRate[entry.FailureRate]
		if rate == nil {
			rate = &RateRecall{FailureRate: entry.FailureRate}
			byRate[entry.FailureRate] = rate
		}
		rate.Total++
		if reported {
			rate.Caught++
			report.TruePositives++
		} else {
			report.FalseNegatives++
		}
	}
	report.Precision = share(report.TruePositives, report.TruePositives+report.FalsePositives)
	report.Recall = share(report.TruePositives, report.TruePositives+report.FalseNegatives)
	for _, r := range slices.Sorted(maps.Keys(byRate)) {
		report.ByRate = append(report.ByRate, *byRate[r])
	}
	return report, nil
}

func share(part, whole int) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole)
}
