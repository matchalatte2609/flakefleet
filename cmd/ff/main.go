// Command ff submits a suite to the coordinator and follows the run, and runs
// the experiments (ff bench).
//
// ff run exits 0 when no test failed, 1 when a test failed or timed out, and 2 when
// the run could not be followed to the end.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
)

const (
	exitOK     = 0
	exitFailed = 1
	exitError  = 2
)

const usage = "usage: ff run [-api URL] [-wait duration] <suite>\n       ff bench <experiment> [flags]"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := command(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func command(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "bench" {
		return bench(ctx, args[1:], stdout, stderr)
	}
	if len(args) == 0 || args[0] != "run" {
		_, _ = fmt.Fprintln(stderr, usage)
		return exitError
	}
	flags := flag.NewFlagSet("ff run", flag.ContinueOnError)
	flags.SetOutput(stderr)
	api := flags.String("api", "http://127.0.0.1:8080", "address of the coordinator's API")
	wait := flags.Duration("wait", 5*time.Minute, "give up after this long")
	if err := flags.Parse(args[1:]); err != nil {
		return exitError
	}
	if flags.NArg() != 1 {
		_, _ = fmt.Fprintln(stderr, usage)
		return exitError
	}

	ctx, cancel := context.WithTimeout(ctx, *wait)
	defer cancel()
	c := client{base: strings.TrimSuffix(*api, "/"), clock: core.SystemClock{}, poll: 200 * time.Millisecond}
	code, err := c.run(ctx, flags.Arg(0), stdout)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "ff:", err)
		return exitError
	}
	return code
}

type client struct {
	base  string
	clock core.Clock
	poll  time.Duration
}

// run creates a run of the suite and prints each test as it finishes.
func (c client) run(ctx context.Context, suite string, out io.Writer) (int, error) {
	body, err := json.Marshal(httpapi.CreateRunRequest{Suite: suite})
	if err != nil {
		return 0, err
	}
	run, err := c.call(ctx, http.MethodPost, "/api/runs", string(body))
	if err != nil {
		return 0, err
	}
	if _, err := fmt.Fprintf(out, "run %s: %d tests\n", run.ID, len(run.Tests)); err != nil {
		return 0, err
	}

	printed := map[core.TestID]bool{}
	count := map[core.TestState]int{}
	for {
		for _, t := range run.Tests {
			if !t.State.Final() || printed[t.ID] {
				continue
			}
			printed[t.ID] = true
			count[t.State]++
			if _, err := fmt.Fprintf(out, "%-9s  %s  (%s)\n", t.State, t.Name, t.Worker); err != nil {
				return 0, err
			}
		}
		if run.Done {
			break
		}
		select {
		case <-c.clock.After(c.poll):
		case <-ctx.Done():
			return 0, fmt.Errorf("run %s not finished: %w", run.ID, ctx.Err())
		}
		if run, err = c.call(ctx, http.MethodGet, "/api/runs/"+string(run.ID), ""); err != nil {
			return 0, err
		}
	}

	_, err = fmt.Fprintf(out, "%d passed, %d flaky, %d failed, %d timed out\n",
		count[core.StatePassed], count[core.StateFlaky], count[core.StateFailed], count[core.StateTimedOut])
	if count[core.StateFailed]+count[core.StateTimedOut] > 0 {
		return exitFailed, err
	}
	return exitOK, err
}

func (c client) call(ctx context.Context, method, path, body string) (httpapi.Run, error) {
	var run httpapi.Run
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, strings.NewReader(body))
	if err != nil {
		return run, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return run, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= http.StatusMultipleChoices {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&failure)
		return run, errors.New(strings.TrimSpace(resp.Status + " " + failure.Error))
	}
	if err := json.NewDecoder(resp.Body).Decode(&run); err != nil {
		return run, fmt.Errorf("read answer: %w", err)
	}
	return run, nil
}
