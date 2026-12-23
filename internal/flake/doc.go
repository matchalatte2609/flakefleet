// Package flake separates flaky tests from real failures. A test is flaky when
// the same test, at the same binary hash, has both passed and failed. It learns
// that only from outcomes: it reads no files and knows nothing about the tests.
package flake
