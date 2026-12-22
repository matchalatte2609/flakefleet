package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// maxOutput is how much of a test's output is kept, counted from the end.
const maxOutput = 64 << 10

// ProcessRunner runs each test in its own process of a compiled Go test binary.
// It kills only that process on a timeout, not processes the test started.
type ProcessRunner struct{}

var _ core.Runner = ProcessRunner{}

// Run implements core.Runner.
func (ProcessRunner) Run(ctx context.Context, binary core.Binary, test core.Test) (core.Result, error) {
	// An absolute path stops a bare file name being looked up in PATH.
	path, err := filepath.Abs(binary.Path)
	if err != nil {
		return core.Result{}, fmt.Errorf("binary %q: %w", binary.Path, err)
	}
	runCtx := ctx
	if test.Timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, test.Timeout)
		defer cancel()
	}

	output := &tail{max: maxOutput}
	cmd := exec.CommandContext(runCtx, path,
		"-test.run=^"+regexp.QuoteMeta(test.Name)+"$", "-test.v", "-test.count=1")
	cmd.Env = os.Environ()
	for k, v := range test.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdout = output
	cmd.Stderr = output
	// Stop waiting for output if a leftover child process keeps the pipe open.
	cmd.WaitDelay = time.Second

	start := time.Now()
	err = cmd.Run()
	result := core.Result{TestID: test.ID, Duration: time.Since(start), Output: output.buf}

	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		// The worker is shutting down, so this says nothing about the test.
		return core.Result{}, ctx.Err()
	case err != nil && errors.Is(runCtx.Err(), context.DeadlineExceeded):
		result.Outcome = core.OutcomeTimedOut
	case errors.As(err, &exit):
		result.Outcome = core.OutcomeFailed
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		return core.Result{}, fmt.Errorf("run %q: %w", test.Name, err)
	case bytes.Contains(output.buf, []byte("testing: warning: no tests to run")):
		// The binary exits 0 when nothing matches, which is not a pass.
		return core.Result{}, fmt.Errorf("test %q in %q: %w", test.Name, path, core.ErrNotFound)
	default:
		result.Outcome = core.OutcomePassed
	}
	return result, nil
}

// tail is a writer that keeps the last max bytes written to it.
type tail struct {
	max int
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if extra := len(t.buf) - t.max; extra > 0 {
		t.buf = append(t.buf[:0], t.buf[extra:]...)
	}
	return len(p), nil
}
