package ledger

import (
	"slices"
	"testing"
)

func sale(t *testing.T) *Journal {
	t.Helper()
	j := NewJournal()
	if err := j.Post(Line{"cash", 500}, Line{"sales", -500}); err != nil {
		t.Fatal(err)
	}
	return j
}

func TestPostedEntryMovesBalances(t *testing.T) {
	j := sale(t)
	if j.Balance("cash") != 500 || j.Balance("sales") != -500 {
		t.Errorf("cash %d, sales %d", j.Balance("cash"), j.Balance("sales"))
	}
}

func TestUnbalancedEntryRefused(t *testing.T) {
	if err := NewJournal().Post(Line{"cash", 500}); err == nil {
		t.Error("a one sided entry was posted")
	}
}

func TestRefusedEntryLeavesNoTrace(t *testing.T) {
	j := NewJournal()
	if err := j.Post(Line{"cash", 500}, Line{"sales", -400}); err == nil || j.Balance("cash") != 0 {
		t.Errorf("Post = %v, cash %d", err, j.Balance("cash"))
	}
}

func TestClosedPeriodRefusesPostings(t *testing.T) {
	j := sale(t)
	j.Close()
	if err := j.Post(Line{"cash", 1}, Line{"sales", -1}); err == nil {
		t.Error("posted into a closed period")
	}
}

func TestEntriesAreCounted(t *testing.T) {
	if got := sale(t).Entries(); got != 1 {
		t.Errorf("Entries = %d", got)
	}
}

func TestAccountsListedByName(t *testing.T) {
	if got := sale(t).Accounts(); !slices.Equal(got, []string{"cash", "sales"}) {
		t.Errorf("Accounts = %v", got)
	}
}

func TestUnusedAccountIsZero(t *testing.T) {
	if got := sale(t).Balance("rent"); got != 0 {
		t.Errorf("Balance = %d", got)
	}
}

func TestPostingCommitsWithoutConflict(t *testing.T) {
	if !Commit() {
		t.Error("the posting was not saved")
	}
}

func TestReportReadsFromPrimary(t *testing.T) {
	nodes := []string{"primary", "primary", "primary", "primary", "replica"}
	if got := ReadNode(nodes); got != "primary" {
		t.Errorf("report read from the %s", got)
	}
}

func TestAuditSampleIncludesLargestEntry(t *testing.T) {
	entries := make([]int, 100)
	for i := range entries {
		entries[i] = i + 1
	}
	if got := AuditSample(entries, 99); !slices.Contains(got, 100) {
		t.Error("the largest entry was not sampled")
	}
}

func TestEmptyJournalHasNoAccounts(t *testing.T) {
	if got := NewJournal().Accounts(); len(got) != 0 {
		t.Errorf("Accounts = %v", got)
	}
}

func TestThreeLineEntryBalances(t *testing.T) {
	j := NewJournal()
	if err := j.Post(Line{"cash", 600}, Line{"sales", -500}, Line{"vat", -100}); err != nil {
		t.Errorf("Post: %v", err)
	}
}
