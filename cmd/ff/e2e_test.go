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
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

var listening = regexp.MustCompile(`INFO listening grpc=(\S+) http=(\S+)`)

// TestEndToEnd builds the three programs and runs them as separate processes.
// With FLAKEFLEET_TEST_DATABASE_URL set, the coordinator uses PostgreSQL and the
// test also restarts it.
func TestEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := build(ctx, t, "./testdata/smoke", "smoke.test")
	suite := filepath.Join(dir, "smoke.test")

	// Set before any program starts, so that its cleanup runs after they stop.
	database := newSchema(ctx, t)
	t.Setenv("FLAKEFLEET_DATABASE_URL", database)

	coordinator := func() (grpcAddr, httpAddr string) {
		t.Helper()
		return startCoordinator(ctx, t, dir, "-suite", "smoke="+suite)
	}
	grpcAddr, httpAddr := coordinator()
	start(ctx, t, dir, "worker", "-coordinator", grpcAddr, "-id", "w1")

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
	// The same binary again: its clean pass comes from the cache, with no worker.
	out, code = ff("run", "-api", "http://"+httpAddr, "-wait", "30s", "-cache", "smoke")
	if code != 0 || !strings.Contains(out, "PASSED     TestHello  (cached)") {
		t.Errorf("cached run exited %d:\n%s", code, out)
	}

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

// TestShopAcrossWorkers runs the 40 sample tests on four workers.
func TestShopAcrossWorkers(t *testing.T) {
	if testing.Short() {
		t.Skip("takes half a minute: some samples hang until their timeout")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	dir := build(ctx, t, "../../corpus/testdata/shop", "shop.test")
	t.Setenv("FLAKEFLEET_DATABASE_URL", newSchema(ctx, t))

	// Long enough for the slow samples on a busy machine.
	grpcAddr, httpAddr := startCoordinator(ctx, t, dir,
		"-test-timeout", "5s", "-suite", "shop="+filepath.Join(dir, "shop.test"))
	for _, id := range []string{"w1", "w2", "w3", "w4"} {
		start(ctx, t, dir, "worker", "-coordinator", grpcAddr, "-id", id, "-parallel", "4")
	}

	out, err := exec.CommandContext(ctx, filepath.Join(dir, "ff"),
		"run", "-api", "http://"+httpAddr, "-wait", "3m", "shop").CombinedOutput()
	// Exit code 1: the suite holds tests that fail on purpose.
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("ff run: %v\n%s", err, out)
	}

	states := map[string]int{}
	workers := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^(\w+) +Test\w+ +\((\w+)\)$`).FindAllStringSubmatch(string(out), -1) {
		states[m[1]]++
		workers[m[2]] = true
	}
	// 3 samples hang, 5 fail, and 5 are flaky, so their state varies.
	total := states["PASSED"] + states["FLAKY"] + states["FAILED"] + states["TIMED_OUT"]
	if total != 40 || states["TIMED_OUT"] != 3 || states["FAILED"] < 5 || states["FAILED"] > 10 {
		t.Errorf("final states %v:\n%s", states, out)
	}
	// Which workers get a shard depends on timing, so only sharing is required.
	if len(workers) < 2 {
		t.Errorf("one worker ran everything:\n%s", out)
	}
	t.Logf("final states %v on %d workers", states, len(workers))
}

// build compiles the three programs and the suite in pkg into a new directory.
func build(ctx context.Context, t *testing.T, pkg, suite string) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"build", "-o", dir + string(os.PathSeparator), "../coordinator", "../worker", "."},
		{"test", "-c", "-o", filepath.Join(dir, suite), pkg},
	} {
		if out, err := exec.CommandContext(ctx, "go", args...).CombinedOutput(); err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// start runs a program until the test ends. It is interrupted first, so that a
// worker can kill the tests it is running.
func start(ctx context.Context, t *testing.T, dir, name string, args ...string) *bufio.Scanner {
	t.Helper()
	_, logs := launch(ctx, t, dir, name, args...)
	return logs
}

// launch is start for a caller that also needs the process.
func launch(ctx context.Context, t *testing.T, dir, name string, args ...string) (*exec.Cmd, *bufio.Scanner) {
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
		_ = cmd.Process.Signal(os.Interrupt)
		kill := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
		defer kill.Stop()
		_ = cmd.Wait()
	})
	return cmd, bufio.NewScanner(stderr)
}

// startCoordinator starts a coordinator on ports of the system's choosing and
// returns the addresses that it logs.
func startCoordinator(ctx context.Context, t *testing.T, dir string, args ...string) (grpcAddr, httpAddr string) {
	t.Helper()
	logs := start(ctx, t, dir, "coordinator",
		append([]string{"-grpc", "127.0.0.1:0", "-http", "127.0.0.1:0"}, args...)...)
	for logs.Scan() {
		if m := listening.FindStringSubmatch(logs.Text()); m != nil {
			return m[1], m[2]
		}
	}
	t.Fatal("the coordinator never listened")
	return "", ""
}

// TestDeadWorkersLoseTheirShards kills one worker mid-run and leaves another
// lease without heartbeats. Both shards finish elsewhere, and a result sent
// under the old lease is rejected.
func TestDeadWorkersLoseTheirShards(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for a lease to expire")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := build(ctx, t, "./testdata/sleepy", "sleepy.test")
	t.Setenv("FLAKEFLEET_DATABASE_URL", newSchema(ctx, t))
	grpcAddr, httpAddr := startCoordinator(ctx, t, dir, "-suite", "sleepy="+filepath.Join(dir, "sleepy.test"))
	api := "http://" + httpAddr

	var run runView
	call(ctx, t, http.MethodPost, api+"/api/runs", `{"suite":"sleepy"}`, &run)
	address := api + "/api/runs/" + run.ID

	// The test itself claims the first shard of ten, and then says nothing.
	conn, err := grpc.NewClient(grpcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	coordinator := pb.NewCoordinatorServiceClient(conn)
	silent, err := coordinator.Claim(ctx, &pb.ClaimRequest{WorkerId: "silent"})
	if err != nil || len(silent.GetShard().GetTests()) != 10 {
		t.Fatalf("Claim = %v, %v", silent, err)
	}

	// w1 gets the other two tests and is killed while it runs them.
	w1, _ := launch(ctx, t, dir, "worker", "-coordinator", grpcAddr, "-id", "w1")
	await(ctx, t, address, &run, func() bool { return run.count("LEASED", "w1") == 2 })
	if err := w1.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	start(ctx, t, dir, "worker", "-coordinator", grpcAddr, "-id", "w2", "-parallel", "4")
	await(ctx, t, address, &run, func() bool { return run.Done })
	if run.count("PASSED", "w2") != 12 {
		t.Errorf("after both leases expired: %+v", run.Tests)
	}

	late, err := coordinator.Report(ctx, &pb.ReportRequest{
		WorkerId: "silent", Lease: silent.GetShard().GetLease(),
		Results: []*pb.Result{{TestId: silent.GetShard().GetTests()[0].GetTestId(), Outcome: pb.Outcome_OUTCOME_FAILED}},
	})
	if err != nil || len(late.GetReceipts()) != 1 || late.GetReceipts()[0] != pb.Receipt_RECEIPT_STALE {
		t.Errorf("late Report = %v, %v, want STALE", late, err)
	}
	var timeline struct {
		Executions []struct{ Name, Worker string }
	}
	call(ctx, t, http.MethodGet, address+"/timeline", "", &timeline)
	recorded := map[string]int{}
	for _, e := range timeline.Executions {
		recorded[e.Name]++
	}
	if len(timeline.Executions) != 12 || len(recorded) != 12 {
		t.Errorf("want one recorded result for each of 12 tests, got %+v", timeline.Executions)
	}
}

// runView is the part of a run that the tests look at.
type runView struct {
	ID    string
	Done  bool
	Tests []struct{ Name, State, Worker string }
}

func (r runView) count(state, worker string) int {
	n := 0
	for _, t := range r.Tests {
		if t.State == state && t.Worker == worker {
			n++
		}
	}
	return n
}

// call sends a request and reads the JSON answer into out.
func call(ctx context.Context, t *testing.T, method, address, body string, out any) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		t.Fatalf("%s %s: status %d", method, address, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		t.Fatal(err)
	}
}

// await reloads the run until ready says so.
func await(ctx context.Context, t *testing.T, address string, run *runView, ready func() bool) {
	t.Helper()
	for {
		*run = runView{}
		call(ctx, t, http.MethodGet, address, "", run)
		if ready() {
			return
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			t.Fatalf("gave up waiting, with %+v", run.Tests)
		}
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

// The one-test suite stands in for the scaling suites, which take far longer.
func TestBenchScaling(t *testing.T) {
	database := os.Getenv("FLAKEFLEET_TEST_DATABASE_URL")
	if database == "" {
		t.Skip("FLAKEFLEET_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := build(ctx, t, "./testdata/smoke", "sleep.test")
	t.Setenv("FLAKEFLEET_DATABASE_URL", database)
	out := filepath.Join(dir, "scaling.json")

	printed, err := exec.CommandContext(ctx, filepath.Join(dir, "ff"), "bench", "scaling",
		"-bin", dir, "-suites", "sleep", "-workers", "1,2", "-reps", "1", "-out", out).CombinedOutput()
	if err != nil {
		t.Fatalf("ff bench: %v\n%s", err, printed)
	}
	var got struct {
		Results []struct {
			Workers, Tests int
			Speedup        float64
		}
	}
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Results) != 2 || got.Results[0].Speedup != 1 || got.Results[1].Workers != 2 || got.Results[1].Tests != 1 {
		t.Errorf("results file:\n%s", body)
	}
}

// Three tests stand in for the mixed suite. Their names are in the order of
// their length, shortest first, so that longest-first has to reorder them.
func TestBenchScheduling(t *testing.T) {
	database := os.Getenv("FLAKEFLEET_TEST_DATABASE_URL")
	if database == "" {
		t.Skip("FLAKEFLEET_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := build(ctx, t, "./testdata/scheduling/three", "mixed.test")
	t.Setenv("FLAKEFLEET_DATABASE_URL", database)

	printed, err := exec.CommandContext(ctx, filepath.Join(dir, "ff"), "bench", "scheduling",
		"-bin", dir, "-workers", "1", "-parallel", "1", "-reps", "1",
		"-out", filepath.Join(dir, "scheduling.json")).CombinedOutput()
	if err != nil || !strings.Contains(string(printed), "longest") {
		t.Fatalf("ff bench: %v\n%s", err, printed)
	}
}

// A small crash experiment, with kills close enough together to strand tests.
func TestBenchCrash(t *testing.T) {
	database := os.Getenv("FLAKEFLEET_TEST_DATABASE_URL")
	if database == "" {
		t.Skip("FLAKEFLEET_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dir := build(ctx, t, "./testdata/crash", "crash.test")
	t.Setenv("FLAKEFLEET_DATABASE_URL", database)
	out := filepath.Join(dir, "crash.json")

	printed, err := exec.CommandContext(ctx, filepath.Join(dir, "ff"), "bench", "crash", "-bin", dir,
		"-runs", "3", "-workers", "2", "-kill-min", "700ms", "-kill-max", "900ms", "-out", out).CombinedOutput()
	if err != nil {
		t.Fatalf("ff bench: %v\n%s", err, printed)
	}
	var got struct {
		Results []struct {
			Tests, Kills int
			Stranded     int `json:"stranded_tests"`
			Lost         int `json:"lost_results"`
			Started      int `json:"executions_started"`
			Twice        int `json:"recorded_more_than_once"`
		}
	}
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	row := got.Results[0]
	if row.Tests != 60 || row.Kills == 0 || row.Stranded == 0 || row.Lost != 0 || row.Twice != 0 || row.Started < 60 {
		t.Errorf("results file:\n%s", body)
	}
}

// The tools an agent uses, over stdio as an agent would, against a real run.
func TestMCPExplainsAFailedRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := build(ctx, t, "./testdata/broken", "broken.test")
	t.Setenv("FLAKEFLEET_DATABASE_URL", newSchema(ctx, t))
	grpcAddr, httpAddr := startCoordinator(ctx, t, dir, "-suite", "broken="+filepath.Join(dir, "broken.test"))
	start(ctx, t, dir, "worker", "-coordinator", grpcAddr, "-id", "w1")
	api := "http://" + httpAddr
	printed, err := exec.CommandContext(ctx, filepath.Join(dir, "ff"), "run", "-api", api, "broken").CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("ff run: %v\n%s", err, printed)
	}

	agent := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := agent.Connect(ctx, &mcp.CommandTransport{
		Command: exec.CommandContext(ctx, filepath.Join(dir, "ff"), "mcp", "-api", api),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	ask := func(tool string, args map[string]any) string {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil || result.IsError || len(result.Content) != 1 {
			t.Fatalf("%s: %+v, %v", tool, result, err)
		}
		text, ok := result.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("%s: %T", tool, result.Content[0])
		}
		return text.Text
	}
	for tool, args := range map[string]map[string]any{
		"list_failures":   {"run_id": 1},
		"get_attempt_log": {"run_id": 1, "test": "TestTotal"},
		"flake_history":   {"run_id": 1, "test": "TestTotal"},
	} {
		got := ask(tool, args)
		if !strings.Contains(got, "TestTotal") || tool != "flake_history" && !strings.Contains(got, "total = 4, want 5") {
			t.Errorf("%s answered %s", tool, got)
		}
	}
}

// The one-test suite stands in for the suites of the cache experiment.
func TestBenchCache(t *testing.T) {
	database := os.Getenv("FLAKEFLEET_TEST_DATABASE_URL")
	if database == "" {
		t.Skip("FLAKEFLEET_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := build(ctx, t, "./testdata/smoke", "mixed.test")
	t.Setenv("FLAKEFLEET_DATABASE_URL", database)
	out := filepath.Join(dir, "cache.json")
	printed, err := exec.CommandContext(ctx, filepath.Join(dir, "ff"), "bench", "cache",
		"-bin", dir, "-suites", "mixed", "-workers", "1", "-reps", "1", "-out", out).CombinedOutput()
	if err != nil {
		t.Fatalf("ff bench: %v\n%s", err, printed)
	}
	body, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(body), `"hit_rate_pct": 100`) {
		t.Errorf("results file: %v\n%s", err, body)
	}
}

// The kill button of the demo: the worker dies, and another finishes its tests.
func TestKillButton(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for a lease to expire")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := build(ctx, t, "./testdata/sleepy", "sleepy.test")
	t.Setenv("FLAKEFLEET_DATABASE_URL", newSchema(ctx, t))
	grpcAddr, httpAddr := startCoordinator(ctx, t, dir, "-demo", "-suite", "sleepy="+filepath.Join(dir, "sleepy.test"))
	api := "http://" + httpAddr

	var run runView
	call(ctx, t, http.MethodPost, api+"/api/runs", `{"suite":"sleepy"}`, &run)
	address := api + "/api/runs/" + run.ID
	w1, logs := launch(ctx, t, dir, "worker", "-coordinator", grpcAddr, "-id", "w1")
	await(ctx, t, address, &run, func() bool { return run.count("LEASED", "w1") > 0 })

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address+"/kill", strings.NewReader(`{"worker":"w1"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("kill: %s", response.Status)
	}
	var printed strings.Builder
	for logs.Scan() {
		printed.WriteString(logs.Text() + "\n")
	}
	var exit *exec.ExitError
	if err := w1.Wait(); !errors.As(err, &exit) || !strings.Contains(printed.String(), "killed by the coordinator") {
		t.Fatalf("w1 ended with %v:\n%s", err, printed.String())
	}

	start(ctx, t, dir, "worker", "-coordinator", grpcAddr, "-id", "w2")
	await(ctx, t, address, &run, func() bool { return run.Done })
	if passed := run.count("PASSED", "w2"); passed == 0 {
		t.Errorf("w2 finished nothing: %+v", run)
	}
}
