package corpus_test

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
)

var testName = regexp.MustCompile(`(?m)^Test\w+$`)

// TestShopSuiteBuilds compiles the sample suite and lists it without running it.
func TestShopSuiteBuilds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shop.test")
	if out, err := exec.Command("go", "test", "-c", "-o", path, "./testdata/shop").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	out, err := exec.Command(path, "-test.list=^Test").Output()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if n := len(testName.FindAll(out, -1)); n != 40 {
		t.Errorf("the suite holds %d tests, want 40:\n%s", n, out)
	}
}
