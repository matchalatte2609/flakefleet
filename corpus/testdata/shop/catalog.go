package shop

import (
	"cmp"
	"crypto/sha256"
	"slices"
	"strings"
)

// Search returns the names that contain the query, ignoring case.
func Search(names []string, query string) []string {
	var found []string
	for _, n := range names {
		if strings.Contains(strings.ToLower(n), strings.ToLower(query)) {
			found = append(found, n)
		}
	}
	slices.Sort(found)
	return found
}

// Slug turns a product name into the last part of its address.
func Slug(name string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), " ", "-")
}

// TopSellers lists products by units sold, most first.
func TopSellers(sold map[string]int) []string {
	names := make([]string, 0, len(sold))
	for n := range sold {
		names = append(names, n)
	}
	slices.SortStableFunc(names, func(a, b string) int { return cmp.Compare(sold[b], sold[a]) })
	return names
}

// Fingerprint hashes a catalog export many times over.
func Fingerprint(data []byte, rounds int) [32]byte {
	sum := sha256.Sum256(data)
	for range rounds {
		sum = sha256.Sum256(sum[:])
	}
	return sum
}
