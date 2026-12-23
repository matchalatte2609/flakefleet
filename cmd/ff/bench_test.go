package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPercentile(t *testing.T) {
	var samples []time.Duration
	for i := 1; i <= 200; i++ {
		samples = append(samples, time.Duration(i))
	}
	for p, want := range map[float64]time.Duration{0: 1, 50: 100, 99: 198, 100: 200} {
		if got := percentile(samples, p); got != want {
			t.Errorf("percentile %v = %d, want %d", p, got, want)
		}
	}
	if got := percentile(samples[:1], 99); got != 1 {
		t.Errorf("percentile of one sample = %d", got)
	}
}

func TestNumbers(t *testing.T) {
	if got, err := numbers("32,1,8,1"); err != nil || !slices.Equal(got, []int{1, 8, 32}) {
		t.Errorf("numbers = %v, %v", got, err)
	}
	for _, bad := range []string{"", "0", "-1", "2x", "1,,2"} {
		if got, err := numbers(bad); err == nil {
			t.Errorf("numbers(%q) = %v, want an error", bad, got)
		}
	}
}

func TestBenchQueue(t *testing.T) {
	url := os.Getenv("FLAKEFLEET_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FLAKEFLEET_TEST_DATABASE_URL is not set")
	}
	t.Setenv("FLAKEFLEET_DATABASE_URL", url)
	path := filepath.Join(t.TempDir(), "results", "queue.json")
	var out, errOut strings.Builder
	args := []string{"bench", "queue", "-claimers", "1,4", "-shards", "20", "-reps", "2", "-out", path}
	if code := command(context.Background(), args, &out, &errOut); code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Machine     machine
		Repetitions int
		Results     []queueRow
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Repetitions != 2 || got.Machine.CPUs < 1 || len(got.Results) != 2 {
		t.Fatalf("results file:\n%s", body)
	}
	for _, row := range got.Results {
		if row.Claims != 40 || row.P50MS <= 0 || row.P99MS < row.P50MS {
			t.Errorf("row = %+v", row)
		}
	}
}
