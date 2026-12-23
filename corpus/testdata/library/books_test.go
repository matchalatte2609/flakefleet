package library

import (
	"slices"
	"testing"
	"time"
)

var shelf = []Book{
	{ISBN: "9780306406157", Title: "The Dispossessed", Author: "Le Guin", Year: 1974},
	{ISBN: "9780141439518", Title: "Emma", Author: "Austen", Year: 1815},
	{ISBN: "9780547773742", Title: "A Wizard of Earthsea", Author: "Le Guin", Year: 1968},
}

func TestISBNChecksumAccepted(t *testing.T) {
	if !ValidISBN13("9780306406157") {
		t.Error("a valid ISBN was rejected")
	}
}

func TestISBNBadChecksumRejected(t *testing.T) {
	if ValidISBN13("9780306406158") {
		t.Error("a wrong check digit was accepted")
	}
}

func TestISBNTooShortRejected(t *testing.T) {
	if ValidISBN13("978030640615") {
		t.Error("twelve digits were accepted")
	}
}

func TestISBNWithHyphensIsAccepted(t *testing.T) {
	if !ValidISBN13("978-0-306-40615-7") {
		t.Error("a valid ISBN was rejected")
	}
}

func TestTitlesGroupedByAuthor(t *testing.T) {
	want := []string{"A Wizard of Earthsea", "The Dispossessed"}
	if got := ByAuthor(shelf, "Le Guin"); !slices.Equal(got, want) {
		t.Errorf("ByAuthor = %v, want %v", got, want)
	}
}

func TestUnknownAuthorHasNoTitles(t *testing.T) {
	if got := ByAuthor(shelf, "Borges"); len(got) != 0 {
		t.Errorf("ByAuthor = %v", got)
	}
}

func TestCitationIncludesYear(t *testing.T) {
	if got := Citation(shelf[1]); got != "Austen (1815). Emma." {
		t.Errorf("Citation = %q", got)
	}
}

func TestShelfmarkUsesAuthorPrefix(t *testing.T) {
	if got := Shelfmark(shelf[1]); got != "AUS-1815" {
		t.Errorf("Shelfmark = %q", got)
	}
}

func TestLeadingTheIsDropped(t *testing.T) {
	if got := SortTitle("The Dispossessed"); got != "Dispossessed" {
		t.Errorf("SortTitle = %q", got)
	}
}

func TestLeadingArticleIgnoredWhenSorting(t *testing.T) {
	if got := SortTitle("A Wizard of Earthsea"); got != "Wizard of Earthsea" {
		t.Errorf("SortTitle = %q, want %q", got, "Wizard of Earthsea")
	}
}

func TestNewArrivalIsSearchableQuickly(t *testing.T) {
	if got := IndexDelay(); got >= 80*time.Millisecond {
		t.Errorf("searchable after %v, want under 80ms", got)
	}
}

func TestFeaturedTitleIsOnTheShelf(t *testing.T) {
	display := []string{"Emma", "Kindred", "Beloved", "Dune", "Momo"}
	if got := Featured(display); got == "Momo" {
		t.Errorf("featured %q, which is out on loan", got)
	}
}
