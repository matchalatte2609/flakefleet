package corpus

import "slices"

// Kind is how a sample test behaves.
type Kind string

// The kinds. Only KindFlaky tests can both pass and fail.
const (
	KindPasses Kind = "passes"
	KindFails  Kind = "fails"
	KindHangs  Kind = "hangs"
	KindFlaky  Kind = "flaky"
)

// Entry is the answer for one sample test.
type Entry struct {
	Suite string
	Name  string
	Kind  Kind
	// FailureRate is the chance that one execution of a flaky test fails. It is
	// zero for the other kinds.
	FailureRate float64
}

// Suites lists the sample suites. Each is the package ./corpus/testdata/<name>.
func Suites() []string {
	names := make([]string, len(suites))
	for i, s := range suites {
		names[i] = s.name
	}
	return names
}

// Key returns the answer for every sample test. Test names are unique across the
// suites.
func Key() []Entry {
	var key []Entry
	for _, s := range suites {
		add := func(kind Kind, rate float64, names []string) {
			for _, n := range names {
				key = append(key, Entry{Suite: s.name, Name: n, Kind: kind, FailureRate: rate})
			}
		}
		add(KindPasses, 0, s.passes)
		add(KindFails, 0, s.fails)
		add(KindHangs, 0, s.hangs)
		for _, rate := range rates(s.flaky) {
			add(KindFlaky, rate, s.flaky[rate])
		}
	}
	return key
}

// rates lists the failure rates of a suite in order, so that Key is stable.
func rates(flaky map[float64][]string) []float64 {
	var out []float64
	for r := range flaky {
		out = append(out, r)
	}
	slices.Sort(out)
	return out
}

type suite struct {
	name                 string
	passes, fails, hangs []string
	flaky                map[float64][]string
}
