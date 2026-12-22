package main_test

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var listening = regexp.MustCompile(`INFO listening grpc=(\S+) http=(\S+)`)

// TestEndToEnd builds the three programs and runs them as separate processes.
func TestEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := t.TempDir()
	goTool := func(args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(ctx, "go", args...).CombinedOutput(); err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, out)
		}
	}
	goTool("build", "-o", dir+string(os.PathSeparator), "../coordinator", "../worker", ".")
	suite := filepath.Join(dir, "smoke.test")
	goTool("test", "-c", "-o", suite, "./testdata/smoke")

	// start runs a program until the test ends.
	start := func(name string, args ...string) *bufio.Scanner {
		t.Helper()
		cmd := exec.CommandContext(ctx, filepath.Join(dir, name), args...)
		stderr, err := cmd.StderrPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatalf("start %s: %v", name, err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
		return bufio.NewScanner(stderr)
	}

	// Port 0 lets the system choose, and the coordinator logs what it got.
	logs := start("coordinator", "-grpc", "127.0.0.1:0", "-http", "127.0.0.1:0", "-suite", "smoke="+suite)
	var grpcAddr, httpAddr string
	for grpcAddr == "" && logs.Scan() {
		if m := listening.FindStringSubmatch(logs.Text()); m != nil {
			grpcAddr, httpAddr = m[1], m[2]
		}
	}
	if grpcAddr == "" {
		t.Fatal("the coordinator never listened")
	}
	start("worker", "-coordinator", grpcAddr, "-id", "w1")

	ff := func(args ...string) (string, int) {
		t.Helper()
		out, err := exec.CommandContext(ctx, filepath.Join(dir, "ff"), args...).CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return string(out), exit.ExitCode()
		}
		if err != nil {
			t.Fatalf("ff: %v", err)
		}
		return string(out), 0
	}

	out, code := ff("run", "-api", "http://"+httpAddr, "-wait", "30s", "smoke")
	if code != 0 || !strings.Contains(out, "PASSED     TestHello  (w1)") || !strings.Contains(out, "1 passed, 0 flaky") {
		t.Errorf("ff run exited %d:\n%s", code, out)
	}
	if out, code := ff("run", "-api", "http://"+httpAddr, "nope"); code != 2 || !strings.Contains(out, "no such suite") {
		t.Errorf("unknown suite exited %d:\n%s", code, out)
	}
}
