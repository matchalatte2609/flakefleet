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
	"syscall"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

// maxOutput is how much of a test's output is kept, counted from the end.
const maxOutput = 64 << 10

// backstop is how long after its timeout the test binary ends itself, which only
// matters if the worker died before it could.
const backstop = 30 * time.Second

// ProcessRunner runs each test in its own process of a compiled Go test binary.
//
// The process leads its own process group. The whole group is killed on a
// timeout or a cancelled context, and whatever is left of it is killed when the
// test ends. A process that moves to another group or session escapes this.
// It works on Unix systems only.
type ProcessRunner struct{}

var _ core.Runner = ProcessRunner{}

// Run implements core.Runner.
func (ProcessRunner) Run(ctx context.Context, binary core.Binary, test core.Test) (core.Result, error) {
	// An absolute path stops a bare file name being looked up in PATH.
	path, err := filepath.Abs(binary.Path)
	if err != nil {
		return core.Result{}, fmt.Errorf("binary %q: %w", binary.Path, err)
	}
	// A rebuilt binary holds other code, so its result must not be recorded
	// under the run's hash. It is checked for every test, since the file can be
	// replaced while a shard runs.
	hash, err := core.HashFile(path)
	if err != nil {
		return core.Result{}, fmt.Errorf("binary %q: %w", path, err)
	}
	if hash != binary.Hash {
		return core.Result{}, fmt.Errorf("binary %q has changed since the run was created", path)
	}
	runCtx := ctx
	if test.Timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, test.Timeout)
		defer cancel()
	}

	output := &tail{max: maxOutput}
	args := []string{"-test.run=^" + regexp.QuoteMeta(test.Name) + "$", "-test.v", "-test.count=1"}
	if test.Timeout > 0 {
		args = append(args, "-test.timeout="+(test.Timeout+backstop).String())
	}
	cmd := exec.CommandContext(runCtx, path, args...)
	cmd.Env = os.Environ()
	for k, v := range test.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdout = output
	cmd.Stderr = output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd.Process.Pid) }
	// Stop waiting for output if a process outside the group keeps the pipe open.
	cmd.WaitDelay = time.Second

	start := time.Now()
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return core.Result{}, ctx.Err()
		}
		return core.Result{}, fmt.Errorf("run %q: %w", test.Name, err)
	}
	err = cmd.Wait()
	duration := time.Since(start)
	// The test may have ended and left processes behind. The group keeps its ID
	// while it has members, and if it has none there is nothing to kill.
	_ = killGroup(cmd.Process.Pid)
	result := core.Result{TestID: test.ID, Duration: duration, Output: output.buf}

	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		// The worker is shutting down, so this says nothing about the test.
		return core.Result{}, ctx.Err()
	case err != nil && !errors.Is(err, exec.ErrWaitDelay) && errors.Is(runCtx.Err(), context.DeadlineExceeded):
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

// killGroup kills every process in the group that pid leads.
func killGroup(pid int) error {
	err := syscall.Kill(-pid, syscall.SIGKILL)
	// macOS answers EPERM for a group whose processes have all exited.
	if errors.Is(err, syscall.ESRCH) || errors.Is(err, syscall.EPERM) {
		return os.ErrProcessDone
	}
	return err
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
