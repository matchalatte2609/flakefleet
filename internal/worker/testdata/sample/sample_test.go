// Package sample is compiled into a test binary by the runner tests.
package sample

import (
	"os"
	"strings"
	"testing"
	"time"
)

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
