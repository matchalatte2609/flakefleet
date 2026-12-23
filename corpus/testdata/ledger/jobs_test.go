package ledger

import (
	"testing"
	"time"
)

func TestSampleSizeRespected(t *testing.T) {
	if got := AuditSample([]int{1, 2, 3, 4}, 2); len(got) != 2 {
		t.Errorf("sampled %v", got)
	}
}

func TestSampleNeverExceedsEntries(t *testing.T) {
	if got := AuditSample([]int{1, 2}, 5); len(got) != 2 {
		t.Errorf("sampled %v", got)
	}
}

func TestLargerBalanceListedFirst(t *testing.T) {
	got := ByBalance([]Account{{"rent", 100}, {"cash", 900}})
	if got[0].Name != "cash" {
		t.Errorf("first is %s", got[0].Name)
	}
}

func TestTrialBalanceListsCashFirst(t *testing.T) {
	got := ByBalance([]Account{{"cash", 500}, {"bank", 500}})
	if got[0].Name != "cash" {
		t.Errorf("first is %s, want cash", got[0].Name)
	}
}

func TestManualAdjustmentWinsOverImport(t *testing.T) {
	manual, imported := make(chan string, 1), make(chan string, 1)
	manual <- "manual"
	imported <- "imported"
	if got := NextChange(manual, imported); got != "manual" {
		t.Errorf("applied the %s change first", got)
	}
}

func TestNightlyCloseFinishesOnTime(t *testing.T) {
	if got := CloseDuration(); got >= 59*time.Minute {
		t.Errorf("close took %v, deadline is 59m", got)
	}
}

func TestPaymentRunBeatsCutoff(t *testing.T) {
	if got := PaymentRunDuration(); got >= 40*time.Second {
		t.Errorf("payments sent after %v, cutoff is 40s", got)
	}
}

func TestShortStatementReconciles(_ *testing.T) {
	var r Reconciler
	r.Start([]int{1, 2, 3}, 10)
	r.Wait()
}

func TestReconciliationDrainsQueue(t *testing.T) {
	var r Reconciler
	r.Start([]int{1, 2, 3, 4, 5, 6, 7, 8}, 5)
	t.Log("waiting for the statement to reconcile")
	r.Wait()
}

func TestAssetFullyDepreciated(t *testing.T) {
	if got := Depreciate(1200, 12, 100*time.Millisecond); got != 0 {
		t.Errorf("book value %d", got)
	}
}

func TestEmptyStatementNeedsNoMatching(t *testing.T) {
	var r Reconciler
	r.Start(nil, 5)
	if got := r.Pending(); got != 0 {
		t.Errorf("Pending = %d", got)
	}
}
