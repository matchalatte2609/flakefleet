package library

import (
	"fmt"
	"slices"
	"strings"
)

// Book is one title in the catalog.
type Book struct {
	ISBN   string
	Title  string
	Author string
	Year   int
}

// ValidISBN13 checks the check digit of a thirteen digit ISBN.
func ValidISBN13(isbn string) bool {
	isbn = strings.ReplaceAll(isbn, " ", "")
	if len(isbn) != 13 {
		return false
	}
	sum := 0
	for i := range len(isbn) {
		d := int(isbn[i] - '0')
		if d < 0 || d > 9 {
			return false
		}
		if i%2 == 1 {
			d *= 3
		}
		sum += d
	}
	return sum%10 == 0
}

// SortTitle is the title as it is filed, without a leading article.
func SortTitle(title string) string {
	return strings.TrimPrefix(title, "The ")
}

// ByAuthor lists the titles of one author in order.
func ByAuthor(books []Book, author string) []string {
	var titles []string
	for _, b := range books {
		if b.Author == author {
			titles = append(titles, b.Title)
		}
	}
	slices.Sort(titles)
	return titles
}

// Citation writes a book as it appears in a reading list.
func Citation(b Book) string {
	return fmt.Sprintf("%s (%d). %s.", b.Author, b.Year, b.Title)
}

// Shelfmark is the label on the spine.
func Shelfmark(b Book) string {
	name := strings.ToUpper(b.Author)
	return fmt.Sprintf("%s-%d", name[:min(3, len(name))], b.Year)
}
