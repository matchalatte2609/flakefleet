// Package sample is compiled into a test binary by the runner tests.
package sample

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain also serves as the child process of the tests that start one.
func TestMain(m *testing.M) {
	if dir := os.Getenv("SAMPLE_CHILD_DIR"); dir != "" && os.Getenv("SAMPLE_IS_CHILD") != "" {
		child(dir)
	}
	os.Exit(m.Run())
}

// child locks dir/lock, writes its process ID to dir/pid and stays alive. The
// lock is free again only once the child is dead. It ends by itself so that a
// broken runner cannot leave it behind for long.
func child(dir string) {
	lock, err := os.Create(dir + "/lock")
	if err != nil {
		os.Exit(1)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		os.Exit(1)
	}
	if err := os.WriteFile(dir+"/pid.tmp", []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		os.Exit(1)
	}
	if err := os.Rename(dir+"/pid.tmp", dir+"/pid"); err != nil {
		os.Exit(1)
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

// startChild starts a child that shares this process's output, and returns once
// the child holds its lock.
func startChild(t *testing.T) {
	dir := os.Getenv("SAMPLE_CHILD_DIR")
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "SAMPLE_IS_CHILD=1")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(dir + "/pid"); err == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func TestHangWithChild(t *testing.T) {
	startChild(t)
	time.Sleep(time.Hour)
}

func TestLeaveChild(t *testing.T) { startChild(t) }

func TestPass(_ *testing.T) {}

func TestFail(t *testing.T) { t.Error("failing on purpose") }

func TestHang(_ *testing.T) { time.Sleep(time.Hour) }

func TestEnv(t *testing.T) {
	if os.Getenv("SAMPLE_VALUE") != "yes" {
		t.Error("SAMPLE_VALUE is not set")
	}
}

func TestNoisy(t *testing.T) {
	t.Log(strings.Repeat("x", 1<<20))
	t.Error("last line")
}
