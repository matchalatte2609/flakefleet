package main_test

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

var listening = regexp.MustCompile(`INFO listening grpc=(\S+) http=(\S+)`)

// TestEndToEnd builds the three programs and runs them as separate processes.
// With FLAKEFLEET_TEST_DATABASE_URL set, the coordinator uses PostgreSQL and the
// test also restarts it.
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

	// Set before any program starts, so that its cleanup runs after they stop.
	database := newSchema(ctx, t)
	t.Setenv("FLAKEFLEET_DATABASE_URL", database)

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

	coordinator := func() (grpcAddr, httpAddr string) {
		t.Helper()
		// Port 0 lets the system choose, and the coordinator logs what it got.
		logs := start("coordinator", "-grpc", "127.0.0.1:0", "-http", "127.0.0.1:0", "-suite", "smoke="+suite)
		for logs.Scan() {
			if m := listening.FindStringSubmatch(logs.Text()); m != nil {
				return m[1], m[2]
			}
		}
		t.Fatal("the coordinator never listened")
		return "", ""
	}
	grpcAddr, httpAddr := coordinator()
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
	checkStream(ctx, t, "http://"+httpAddr+"/api/runs/1/events")

	if database == "" {
		return
	}
	// A second coordinator stands in for a restart: it shares only the database.
	_, httpAddr = coordinator()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+httpAddr+"/api/runs/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var run struct {
		Done  bool
		Tests []struct{ Name, State, Worker string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&run); err != nil {
		t.Fatal(err)
	}
	if !run.Done || len(run.Tests) != 1 || run.Tests[0].State != "PASSED" || run.Tests[0].Worker != "w1" {
		t.Errorf("after a restart, run 1 is %+v (status %d)", run, resp.StatusCode)
	}
}

// checkStream reads the live stream of the finished run, which holds the changes
// that the worker's calls caused.
func checkStream(ctx context.Context, t *testing.T, address string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var states []string
	lines := bufio.NewScanner(resp.Body)
	for len(states) < 2 && lines.Scan() {
		data, ok := strings.CutPrefix(lines.Text(), "data: ")
		var event struct{ State string }
		if ok && json.Unmarshal([]byte(data), &event) == nil && event.State != "" {
			states = append(states, event.State)
		}
	}
	if strings.Join(states, " ") != "LEASED PASSED" {
		t.Errorf("stream of %s (status %d) held %v", address, resp.StatusCode, states)
	}
}

// newSchema returns the URL of an empty PostgreSQL schema that is dropped when
// the test ends, or "" if FLAKEFLEET_TEST_DATABASE_URL is not set.
func newSchema(ctx context.Context, t *testing.T) string {
	t.Helper()
	base := os.Getenv("FLAKEFLEET_TEST_DATABASE_URL")
	if base == "" {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal("FLAKEFLEET_TEST_DATABASE_URL must be a URL")
	}
	schema := "test_e2e_" + strings.ToLower(rand.Text())
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		if _, err := conn.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("drop schema: %v", err)
		}
	})
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	return u.String()
}
