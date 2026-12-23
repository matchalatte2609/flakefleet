// Package corpus holds the sample test suites that flakefleet runs, the answer
// key that says how each of their tests behaves, and the scoring of a run against
// that key. The suites live under testdata so that "go test ./..." leaves them
// alone. Build one with
//
//	go test -c -o bin/shop.test ./corpus/testdata/shop
//
// The key is for scoring only. Nothing that decides the state of a test may use
// it: internal/flake does not import this package, and a test here keeps it so.
package corpus
