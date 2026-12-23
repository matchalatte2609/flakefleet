package core

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"maps"
	"slices"
	"time"
)

// The identifiers are distinct types so that one cannot be passed for another.

// RunID identifies a run of a suite.
type RunID string

// ShardID identifies a shard.
type ShardID string

// TestID identifies one test of one run.
type TestID string

// WorkerID identifies a worker.
type WorkerID string

// Test is one test function to execute.
type Test struct {
	ID      TestID
	Name    string
	Timeout time.Duration
	// Env is the declared environment of the test.
	Env map[string]string
}

// Binary is a precompiled Go test binary.
type Binary struct {
	Path string
	Hash string
}

// Lease is one claim of one shard.
type Lease struct {
	ShardID ShardID
	// Attempt is the fencing number. Every claim of the shard raises it.
	Attempt int64
	Worker  WorkerID
	Expires time.Time
}

// Shard is a batch of tests from one binary, claimed and run together.
type Shard struct {
	ID     ShardID
	RunID  RunID
	Binary Binary
	Tests  []Test
	// TraceParent is the run's RunSpec.TraceParent.
	TraceParent string
}

// Result is the outcome of one execution of one test.
type Result struct {
	TestID   TestID
	Outcome  Outcome
	Duration time.Duration
	Output   []byte
}

// CacheKey identifies a test for the result cache: the binary hash, the test
// name and the declared environment.
func CacheKey(binaryHash, testName string, env map[string]string) string {
	h := sha256.New()
	// Each part is length-prefixed so that different inputs cannot run together.
	write := func(s string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	write(binaryHash)
	write(testName)
	for _, k := range slices.Sorted(maps.Keys(env)) {
		write(k)
		write(env[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}
