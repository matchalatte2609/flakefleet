package corpus_test

import (
	"slices"
	"testing"

	"github.com/matchalatte2609/flakefleet/corpus"
	"github.com/matchalatte2609/flakefleet/internal/core"
)

func TestScore(t *testing.T) {
	got, err := corpus.Score(map[string]core.TestState{
		"TestCartAddsNewLine":                        core.StatePassed,
		"TestCartRejectsNegativePrice":               core.StateFlaky, // false positive
		"TestOutboxFlushesDuplicateNotices":          core.StateTimedOut,
		"TestPaymentCaptureAgainstSandbox":           core.StatePassed, // 5%, missed
		"TestPaymentRetryDelayStaysWithinBudget":     core.StateFlaky,  // 20%
		"TestNotificationPrefersEmailWhenBothArrive": core.StateFailed, // 50%, missed
		"TestReturnDeskPrefersScanner":               core.StateFlaky,  // 50%
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.TruePositives != 2 || got.FalsePositives != 1 || got.FalseNegatives != 2 || got.TrueNegatives != 2 {
		t.Errorf("counts = %+v", got)
	}
	if got.Precision != 2.0/3 || got.Recall != 0.5 {
		t.Errorf("precision %v, recall %v", got.Precision, got.Recall)
	}
	want := []corpus.RateRecall{{0.05, 0, 1}, {0.2, 1, 1}, {0.5, 1, 2}}
	if !slices.Equal(got.ByRate, want) {
		t.Errorf("by rate = %v, want %v", got.ByRate, want)
	}
}

func TestScoreOfNothingIsZero(t *testing.T) {
	got, err := corpus.Score(nil)
	if err != nil || got.Precision != 0 || got.Recall != 0 {
		t.Errorf("Score = %+v, %v", got, err)
	}
}

func TestScoreRefusesWhatItCannotJudge(t *testing.T) {
	for name, states := range map[string]map[string]core.TestState{
		"unknown test":  {"TestNoSuchThing": core.StatePassed},
		"unfinished":    {"TestCartAddsNewLine": core.StateLeased},
		"missing state": {"TestCartAddsNewLine": ""},
	} {
		if _, err := corpus.Score(states); err == nil {
			t.Errorf("%s was scored", name)
		}
	}
}
