package worker_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/worker"
)

// requireChildDead fails unless the sample child that used dir has died.
func requireChildDead(t *testing.T, dir string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "pid"))
	if err != nil {
		t.Fatalf("the child never started: %v", err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatalf("child pid: %v", err)
	}
	lock, err := os.Open(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	// A killed process takes a moment to release its lock.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			t.Fatalf("flock: %v", err)
		}
		if time.Now().After(deadline) {
			// The held lock shows that the pid still belongs to our child.
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("child %d is still alive", pid)
		}
	}
}

func TestProcessRunnerKillsChildren(t *testing.T) {
	binary := buildSample(t)
	run := func(ctx context.Context, name string, timeout time.Duration) (core.Result, string, error) {
		dir := t.TempDir()
		result, err := worker.ProcessRunner{}.Run(ctx, binary,
			core.Test{Name: name, Timeout: timeout, Env: map[string]string{"SAMPLE_CHILD_DIR": dir}})
		return result, dir, err
	}

	t.Run("timeout", func(t *testing.T) {
		got, dir, err := run(context.Background(), "TestHangWithChild", 5*time.Second)
		if err != nil || got.Outcome != core.OutcomeTimedOut {
			t.Fatalf("Run = %s, %v\n%s", got.Outcome, err, got.Output)
		}
		requireChildDead(t, dir)
	})

	t.Run("passed test that left a child", func(t *testing.T) {
		got, dir, err := run(context.Background(), "TestLeaveChild", time.Minute)
		if err != nil || got.Outcome != core.OutcomePassed {
			t.Fatalf("Run = %s, %v\n%s", got.Outcome, err, got.Output)
		}
		requireChildDead(t, dir)
	})

	t.Run("cancelled", func(t *testing.T) {
		dir := t.TempDir()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			// Cancel once the child is running, or give up with the test's timeout.
			for ctx.Err() == nil {
				if _, err := os.Stat(filepath.Join(dir, "pid")); err == nil {
					cancel()
				}
				time.Sleep(time.Millisecond)
			}
		}()
		got, err := worker.ProcessRunner{}.Run(ctx, binary, core.Test{
			Name: "TestHangWithChild", Timeout: 30 * time.Second,
			Env: map[string]string{"SAMPLE_CHILD_DIR": dir},
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run = %s, %v, want context.Canceled", got.Outcome, err)
		}
		requireChildDead(t, dir)
	})
}
