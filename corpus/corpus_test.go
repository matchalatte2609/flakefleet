package corpus_test

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/corpus"
	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/worker"
)

var testName = regexp.MustCompile(`(?m)^Test\w+$`)

// slow are the tests that take about a second or more, which run only once here.
var slow = []string{
	"TestCatalogExportWritesEveryProduct", "TestCatalogFingerprintIsStable", "TestInventoryHoldLapsesAfterDeadline",
	"TestOverdueSweepThrottlesEmails", "TestNightAuditPostsEveryFolio", "TestManifestUploadPacesRequests",
	"TestAssetFullyDepreciated",
}

var binaries struct {
	sync.Once
	dir string
	err error
	out []byte
}

func TestMain(m *testing.M) {
	code := m.Run()
	if binaries.dir != "" {
		_ = os.RemoveAll(binaries.dir)
	}
	os.Exit(code)
}

// build compiles every sample suite once and returns the path of one.
func build(t *testing.T, suite string) string {
	t.Helper()
	binaries.Do(func() {
		if binaries.dir, binaries.err = os.MkdirTemp("", "corpus"); binaries.err != nil {
			return
		}
		for _, name := range corpus.Suites() {
			path := filepath.Join(binaries.dir, name+".test")
			binaries.out, binaries.err = exec.Command("go", "test", "-c", "-o", path, "./testdata/"+name).CombinedOutput()
			if binaries.err != nil {
				return
			}
		}
	})
	if binaries.err != nil {
		t.Fatalf("build: %v\n%s", binaries.err, binaries.out)
	}
	return filepath.Join(binaries.dir, suite+".test")
}

func TestKeyMatchesTheBinaries(t *testing.T) {
	listed := map[string]string{}
	for _, suite := range corpus.Suites() {
		out, err := exec.Command(build(t, suite), "-test.list=^Test").Output()
		if err != nil {
			t.Fatalf("list %s: %v", suite, err)
		}
		for _, name := range testName.FindAllString(string(out), -1) {
			if other, ok := listed[name]; ok {
				t.Errorf("%s is in both %s and %s", name, other, suite)
			}
			listed[name] = suite
		}
	}

	keyed := map[string]string{}
	perSuite := map[string]int{}
	for _, e := range corpus.Key() {
		if _, ok := keyed[e.Name]; ok {
			t.Errorf("the key holds %s twice", e.Name)
		}
		keyed[e.Name] = e.Suite
		perSuite[e.Suite]++
		if listed[e.Name] != e.Suite {
			t.Errorf("the key puts %s in %s, the binaries in %q", e.Name, e.Suite, listed[e.Name])
		}
		if flaky := e.Kind == corpus.KindFlaky; flaky != (e.FailureRate > 0 && e.FailureRate < 1) {
			t.Errorf("%s: kind %s with failure rate %v", e.Name, e.Kind, e.FailureRate)
		}
	}
	for name, suite := range listed {
		if _, ok := keyed[name]; !ok {
			t.Errorf("the key lacks %s of %s", name, suite)
		}
	}
	if len(listed) != 200 || perSuite["shop"] != 40 {
		t.Errorf("%d tests, %d of them in shop, want 200 and 40", len(listed), perSuite["shop"])
	}
}

// TestDeclaredRatesAreReal runs every test that is neither slow nor hanging many
// times in one process. A test that always passes or fails must do so every time.
// A flaky one must fail within six standard deviations of its declared rate,
// which chance alone breaks about once in a hundred million runs.
func TestDeclaredRatesAreReal(t *testing.T) {
	const flakyRuns, steadyRuns = 20_000, 100
	failure := regexp.MustCompile(`(?m)^--- FAIL: (Test\w+) `)

	for _, suite := range corpus.Suites() {
		t.Run(suite, func(t *testing.T) {
			path := build(t, suite)
			var steady, flaky []corpus.Entry
			for _, e := range corpus.Key() {
				switch {
				case e.Suite != suite || e.Kind == corpus.KindHangs || slices.Contains(slow, e.Name):
				case e.Kind == corpus.KindFlaky:
					flaky = append(flaky, e)
				default:
					steady = append(steady, e)
				}
			}
			for _, batch := range []struct {
				runs    int
				entries []corpus.Entry
			}{{steadyRuns, steady}, {flakyRuns, flaky}} {
				names := make([]string, len(batch.entries))
				for i, e := range batch.entries {
					names[i] = e.Name
				}
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				// The exit status is 1 whenever anything fails, so only the output counts.
				out, err := exec.CommandContext(ctx, path, "-test.run=^("+strings.Join(names, "|")+")$",
					"-test.count="+strconv.Itoa(batch.runs), "-test.timeout=90s").CombinedOutput()
				if ctx.Err() != nil || strings.Contains(string(out), "panic:") {
					t.Fatalf("run: %v\n%.2000s", err, out)
				}
				failed := map[string]int{}
				for _, m := range failure.FindAllSubmatch(out, -1) {
					failed[string(m[1])]++
				}
				for _, e := range batch.entries {
					want := e.FailureRate
					if e.Kind == corpus.KindFails {
						want = 1
					}
					got := float64(failed[e.Name]) / float64(batch.runs)
					tolerance := 6 * math.Sqrt(want*(1-want)/float64(batch.runs))
					if math.Abs(got-want) > tolerance {
						t.Errorf("%s failed %v of the time, the key says %v", e.Name, got, want)
					}
				}
			}
		})
	}
}

// TestSlowAndHangingTests runs the rest once each, as a worker would.
func TestSlowAndHangingTests(t *testing.T) {
	seen := 0
	for _, e := range corpus.Key() {
		want, timeout := core.OutcomePassed, time.Minute
		switch {
		case e.Kind == corpus.KindHangs:
			want, timeout = core.OutcomeTimedOut, 3*time.Second
		case !slices.Contains(slow, e.Name):
			continue
		case e.Kind != corpus.KindPasses:
			t.Errorf("%s is slow and %s, which nothing here checks", e.Name, e.Kind)
			continue
		default:
			seen++
		}
		path := build(t, e.Suite)
		hash, err := core.HashFile(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(e.Name, func(t *testing.T) {
			t.Parallel()
			result, err := worker.ProcessRunner{}.Run(context.Background(),
				core.Binary{Path: path, Hash: hash}, core.Test{Name: e.Name, Timeout: timeout})
			if err != nil || result.Outcome != want {
				t.Errorf("outcome %s, %v, want %s\n%s", result.Outcome, err, want, result.Output)
			}
		})
	}
	if seen != len(slow) {
		t.Errorf("the key holds %d of the %d slow tests", seen, len(slow))
	}
}

// TestDetectorCannotReadTheKey keeps the detector to what it is given: it may
// import neither this package nor anything that reads files.
func TestDetectorCannotReadTheKey(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", `{{join .Imports "\n"}}`, "../internal/flake").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	allowed := []string{"slices", "github.com/matchalatte2609/flakefleet/internal/core"}
	for _, path := range strings.Fields(string(out)) {
		if !slices.Contains(allowed, path) {
			t.Errorf("internal/flake imports %s", path)
		}
	}
}
